from copy import deepcopy
import os
import subprocess
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

from canonical_completion_guard import REPO_ROOT, infer_impacted_subsystems, required_contract_updates
from repo_file_io import canonical_workspace_repos_root, strip_local_git_env
from subsystem_lookup import lookup_paths, normalize_input_path, parse_args, render_pretty
from subsystem_lookup import _load_lookup_evidence
from subsystem_contracts import load_contract_index


PATROL_PAGE_AND_STATE_EXACT_FILES = [
    "frontend-modern/src/api/__tests__/patrolAttention.test.ts",
    "frontend-modern/src/components/Brand/__tests__/PulsePatrolLogo.test.tsx",
    "frontend-modern/src/features/patrol/__tests__/PatrolAttentionWorkbench.test.tsx",
    "frontend-modern/src/features/patrol/__tests__/PatrolIntelligenceHeader.test.ts",
    "frontend-modern/src/features/patrol/__tests__/PatrolObjectivesPanel.test.tsx",
    "frontend-modern/src/features/patrol/__tests__/PatrolRecentWorkPanel.test.tsx",
    "frontend-modern/src/features/patrol/__tests__/PatrolSetupPanel.render.test.tsx",
    "frontend-modern/src/features/patrol/__tests__/patrolControlPresentation.test.ts",
    "frontend-modern/src/features/patrol/__tests__/patrolHomePresentation.test.ts",
    "frontend-modern/src/features/patrol/__tests__/patrolInvestigationContextModel.test.ts",
    "frontend-modern/src/features/patrol/__tests__/patrolRunAcceptance.test.ts",
    "frontend-modern/src/features/patrol/__tests__/patrolSetupModel.test.ts",
    "frontend-modern/src/features/patrol/__tests__/usePatrolIntelligenceState.test.ts",
    "frontend-modern/src/pages/__tests__/AIIntelligence.test.tsx",
    "frontend-modern/src/stores/__tests__/aiIntelligence.test.ts",
    "frontend-modern/src/stores/__tests__/aiIntelligenceSummaryModel.test.ts",
    "frontend-modern/src/utils/__tests__/patrolPagePresentation.test.ts",
    "tests/integration/tests/18-patrol-runtime-state.spec.ts",
    "tests/integration/tests/78-monitor-first-patrol-workbench.spec.ts",
    "tests/integration/tests/91-operational-trust-attention-workbench.spec.ts",
]

PLATFORM_CONNECTIONS_WORKSPACE_EXACT_FILES = [
    "frontend-modern/src/components/Settings/ConnectionEditor/__tests__/ConnectionEditor.test.tsx",
    "frontend-modern/src/components/Settings/__tests__/InfrastructureWorkspace.test.tsx",
    "frontend-modern/src/components/Settings/__tests__/settingsArchitecture.test.ts",
    "frontend-modern/src/components/Settings/__tests__/useTrueNASSettingsPanelState.test.tsx",
    "frontend-modern/src/components/Settings/__tests__/useVMwareSettingsPanelState.test.tsx",
    "frontend-modern/src/utils/__tests__/clusterEndpointPresentation.test.ts",
    "frontend-modern/src/utils/__tests__/proxmoxSettingsPresentation.test.ts",
    "tests/integration/tests/21-truenas-settings-platform-connections.spec.ts",
    "tests/integration/tests/22-vmware-settings-platform-connections.spec.ts",
]

CONNECTIONS_LEDGER_WORKSPACE_EXACT_FILES = [
    "frontend-modern/src/components/Settings/__tests__/InfrastructureWorkspace.test.tsx",
    "frontend-modern/src/components/Settings/__tests__/settingsArchitecture.test.ts",
]

RELEASE_PROMOTION_METADATA_EXACT_FILES = [
    "frontend-modern/src/components/__tests__/whatsNewModel.test.ts",
    "frontend-modern/src/utils/__tests__/docsLinks.test.ts",
    "pulse-enterprise:scripts/validate-pro-release-line_test.sh",
    "pulse-pro:scripts/tests/test_validate_paid_runtime_distribution.py",
    "scripts/installtests/build_release_assets_test.go",
    "scripts/release_control/internal/record_rc_to_ga_rehearsal_test.py",
    "scripts/release_control/internal/release_preflight_test.py",
    "scripts/release_control/mobile_release_gate_test.py",
    "scripts/release_control/release_promotion_policy_support_test.py",
    "scripts/release_control/release_promotion_policy_test.py",
    "scripts/release_control/render_release_body_test.py",
    "scripts/release_control/resolve_release_promotion_test.py",
    "scripts/release_control/stable_patch_test.py",
    "scripts/release_control/validate_artifact_release_line_test.py",
    "scripts/release_control/verify_github_release_integrity_test.py",
]


def _contract_reference(contract_path: str, needle: str, runtime_path: str) -> dict:
    lines = (REPO_ROOT / contract_path).read_text(encoding="utf-8").splitlines()
    current_heading = None
    current_heading_line = None

    for line_number, line in enumerate(lines, start=1):
        if line.startswith("## "):
            current_heading = line
            current_heading_line = line_number
        if needle in line:
            if current_heading is None or current_heading_line is None:
                raise AssertionError(
                    f"reference {needle!r} in {contract_path} has no enclosing heading"
                )
            return {
                "heading": current_heading,
                "path": runtime_path,
                "line": line_number,
                "heading_line": current_heading_line,
            }

    raise AssertionError(f"reference {needle!r} not found in {contract_path}")


class SubsystemLookupSourceTest(unittest.TestCase):
    """Exercise real source ingestion separately from static ownership cases."""

    def test_public_lookup_loads_fresh_evidence_on_every_invocation(self) -> None:
        with patch("subsystem_lookup._load_lookup_evidence", wraps=_load_lookup_evidence) as load:
            first = lookup_paths(["README.md"])
            second = lookup_paths(["README.md"])
        self.assertEqual(load.call_count, 2)
        self.assertEqual(first, second)

    def test_invalid_live_registry_is_not_replaced_by_previous_evidence(self) -> None:
        lookup_paths(["README.md"])
        with patch("subsystem_lookup.load_subsystem_rules", side_effect=ValueError("invalid verification policy")):
            with self.assertRaisesRegex(ValueError, "invalid verification policy"):
                lookup_paths(["README.md"])

    def test_lookup_evidence_reloads_every_source(self) -> None:
        sources = [
            {"rules": [{"id": "before"}], "index": {"before": {}},
             "registry": {"shared_ownerships": [{"path": "before.go"}]}, "status": {"before": True}},
            {"rules": [], "index": {}, "registry": {}, "status": {}},
        ]
        with patch("subsystem_lookup.load_subsystem_rules", side_effect=[item["rules"] for item in sources]) as rules, \
             patch("subsystem_lookup.load_contract_index", side_effect=[item["index"] for item in sources]) as contracts, \
             patch("subsystem_lookup.load_registry_payload", side_effect=[item["registry"] for item in sources]) as registry, \
             patch("subsystem_lookup.load_status_payload", side_effect=[item["status"] for item in sources]) as status, \
             patch("subsystem_lookup.audit_status_payload", side_effect=lambda value: value) as audit:
            first, second = _load_lookup_evidence(), _load_lookup_evidence()
        for reader in (rules, contracts, registry, status, audit):
            self.assertEqual(reader.call_count, 2)
        self.assertEqual(first.rules, sources[0]["rules"])
        self.assertEqual(first.contract_index, sources[0]["index"])
        self.assertEqual(first.shared_ownership_by_path, {"before.go": {"path": "before.go"}})
        self.assertEqual(first.status_report, sources[0]["status"])
        self.assertEqual(second.rules, [])
        self.assertEqual(second.contract_index, {})
        self.assertEqual(second.shared_ownership_by_path, {})
        self.assertEqual(second.status_report, {})

    def test_classification_does_not_mutate_its_evidence_fixture(self) -> None:
        evidence = _load_lookup_evidence()
        before = deepcopy(evidence)
        with patch("subsystem_lookup._load_lookup_evidence", return_value=evidence):
            for lean in (False, True):
                result = lookup_paths([
                    "internal/api/resourceapi/resources.go", "tests/example.spec.ts", "README.md",
                ], lean=lean)
                self.assertTrue(result["files"])
        self.assertEqual(evidence, before)

    def test_lookup_reads_the_complete_contract_index_once(self) -> None:
        path = "internal/unifiedresources/views.go"
        with patch("subsystem_lookup.load_contract_index", wraps=load_contract_index) as load:
            with patch("canonical_completion_guard.load_contract_index", side_effect=AssertionError("duplicate read")):
                result = lookup_paths([path])
        self.assertEqual(load.call_count, 1)
        self.assertTrue(result["required_contract_updates"])
        self.assertTrue(any(item["reason"] == "dependent-reference" for item in result["required_contract_updates"]))

    def test_lookup_rereads_changed_and_removed_contracts_on_each_call(self) -> None:
        path = "internal/unifiedresources/views.go"
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            contracts = root / "contracts"
            contracts.mkdir()
            contract = contracts / "dependent.md"
            text = '# Example\n\n## Contract Metadata\n\n```json\n{"subsystem_id":"example"}\n```\n\n## Shared Boundaries\n\n1. `PATH`\n'
            contract.write_text(text.replace("PATH", "internal/not-touched.go"), encoding="utf-8")
            with patch("subsystem_contracts.REPO_ROOT", root), patch("subsystem_contracts.CONTRACTS_DIR", contracts):
                before = lookup_paths([path])
                contract.write_text(text.replace("PATH", path), encoding="utf-8")
                changed = lookup_paths([path])
                contract.unlink()
                removed = lookup_paths([path])
        def dependent(result):
            return [item for item in result["required_contract_updates"] if item["contract"] == "contracts/dependent.md"]
        self.assertEqual(dependent(before), [])
        self.assertEqual(len(dependent(changed)), 1)
        self.assertEqual(dependent(changed)[0]["touched_runtime_files"], [path])
        self.assertEqual(dependent(changed)[0]["matched_reference_details"], [
            {"heading": "## Shared Boundaries", "path": path, "line": 11, "heading_line": 9},
        ])
        self.assertEqual(dependent(removed), [])


class SubsystemLookupTest(unittest.TestCase):
    """Assert current ownership routes against one real, per-suite fixture.

    These cases do not edit source: repeating full contract ingestion and the
    status audit for each path obscures their classification purpose and adds
    substantial I/O. The source tests above deliberately use the live loader.
    Every assertion still exercises lookup_paths and its real rule/verification
    logic; only the unchanged evidence input is shared and isolated per test.
    """

    @classmethod
    def setUpClass(cls) -> None:
        cls.evidence = _load_lookup_evidence()

    def setUp(self) -> None:
        evidence = deepcopy(self.evidence)
        loader = patch("subsystem_lookup._load_lookup_evidence", return_value=evidence)
        loader.start()
        self.addCleanup(loader.stop)

    def test_shared_index_preserves_every_current_owner_and_dependent_requirement(self) -> None:
        index = load_contract_index()
        paths = sorted({str(ref["path"]) for entry in index.values() for ref in entry["path_references"]})
        impacted = infer_impacted_subsystems(paths)
        expected = required_contract_updates(paths, impacted)
        with patch("canonical_completion_guard.load_contract_index", side_effect=AssertionError("duplicate read")):
            self.assertEqual(required_contract_updates(paths, impacted, contract_index=index), expected)

    def test_standalone_guards_keep_their_selected_contract_source(self) -> None:
        for options in ({}, {"use_staged_contract_index": True}, {"revision": "example-commit"}):
            with self.subTest(options=options):
                with patch("canonical_completion_guard.load_contract_index", return_value={}) as load:
                    self.assertEqual(required_contract_updates([], {}, **options), {})
                load.assert_called_once_with(staged=options.get("use_staged_contract_index", False), revision=options.get("revision"))
        for options in ({"use_staged_contract_index": True}, {"revision": "example-commit"}):
            with self.subTest(options=options):
                with self.assertRaisesRegex(ValueError, "working-tree lookup"):
                    required_contract_updates([], {}, contract_index={}, **options)

    def test_replication_inventory_uses_complete_wire_and_consumer_proof(self):
        paths = [
            "frontend-modern/src/features/proxmox/proxmoxReplicationInventory.ts",
            "frontend-modern/src/features/proxmox/ProxmoxReplicationTable.tsx",
        ]
        result = lookup_paths(paths)
        self.assertEqual(result["unowned_runtime_files"], [])
        for entry in result["files"]:
            match = next(item for item in entry["matches"] if item["subsystem"] == "unified-resources")
            proof = match["verification_requirement"]
            self.assertEqual(proof["id"], "replication-inventory")
            self.assertFalse(proof["allow_same_subsystem_tests"])
            self.assertEqual(proof["test_prefixes"], [])
            self.assertIn("frontend-modern/src/features/proxmox/__tests__/proxmoxReplicationInventory.test.ts", proof["exact_files"])
            self.assertIn("frontend-modern/src/features/proxmox/__tests__/ProxmoxReplicationTable.test.tsx", proof["exact_files"])
            self.assertIn("frontend-modern/src/features/proxmox/__tests__/ProxmoxPageSurface.contract.test.tsx", proof["exact_files"])


    def test_sso_provider_management_uses_label_and_runtime_proof(self) -> None:
        result = lookup_paths(["internal/api/identity_sso_handlers.go"])
        file_result = result["files"][0]
        match = next(item for item in file_result["matches"] if item["subsystem"] == "api-contracts")
        proof = match["verification_requirement"]
        self.assertEqual(proof["id"], "sso-provider-management")
        self.assertFalse(proof["allow_same_subsystem_tests"])
        self.assertEqual(proof["test_prefixes"], [])
        self.assertIn("internal/api/sso_provider_name_test.go", proof["exact_files"])
        self.assertIn("internal/api/sso_presentation_update_test.go", proof["exact_files"])
        self.assertIn("internal/api/sso_config_preservation_test.go", proof["exact_files"])

    def test_proxmox_update_json_uses_authoritative_wire_proof(self) -> None:
        result = lookup_paths(["internal/unifiedresources/proxmox_update_evidence_json.go"])
        self.assertEqual(result["unowned_runtime_files"], [])
        matches = result["files"][0]["matches"]
        self.assertEqual(len(matches), 1)
        self.assertEqual(matches[0]["subsystem"], "unified-resources")
        proof = matches[0]["verification_requirement"]
        self.assertEqual(proof["id"], "proxmox-update-evidence-json")
        self.assertEqual(proof["exact_files"], ["internal/unifiedresources/proxmox_update_evidence_test.go"])

    def test_release_presentation_proofs_do_not_widen_promotion_metadata(self):
        paths = [
            ".github/PULL_REQUEST_TEMPLATE.md",
            "docs/releases/RELEASE_NOTES_TEMPLATE.md",
            "frontend-modern/src/components/WhatsNewCard.tsx",
            "frontend-modern/src/components/WhatsNewContent.tsx",
            "frontend-modern/src/components/whatsNewModel.ts",
            "scripts/capture-release-note-visuals.sh",
            "scripts/generate-release-notes.sh",
            "VERSION",
        ]
        result = lookup_paths(paths)
        self.assertEqual(result["unowned_runtime_files"], [])
        for entry in result["files"]:
            requirement = next(
                match["verification_requirement"]
                for match in entry["matches"]
                if match["subsystem"] == "deployment-installability"
            )
            if entry["path"] == "VERSION":
                self.assertEqual(requirement["id"], "release-promotion-metadata-runtime")
                self.assertNotIn(
                    "scripts/release_control/capture_release_note_visuals.test.mjs",
                    requirement["exact_files"],
                )
            else:
                self.assertEqual(requirement["id"], "release-note-presentation")
                self.assertIn(
                    "scripts/release_control/capture_release_note_visuals.test.mjs",
                    requirement["exact_files"],
                )

    def test_demo_transaction_sources_have_connected_proof_without_widening_release_metadata(self):
        for path in (".github/scripts/demo-runtime-transaction.py", ".github/scripts/dispatch-demo-runtime.py",
                     ".github/scripts/tests/demo_runtime_native.py", ".github/workflows/demo-runtime-native.yml"):
            with self.subTest(path=path):
                result = lookup_paths([path])
                self.assertEqual(result["unowned_runtime_files"], [])
                self.assertEqual({item["subsystem"] for item in result["impacted_subsystems"]}, {"deployment-installability"})
                requirement = result["files"][0]["matches"][0]["verification_requirement"]
                self.assertEqual(requirement["id"], "demo-runtime-transaction")
                self.assertEqual(sorted(requirement["exact_files"]), [
                    ".github/scripts/tests/test_demo_runtime_transaction.py",
                    "scripts/installtests/demo_transaction_test.go",
                ])

    def git(self, repo_root: Path, *args: str) -> None:
        subprocess.run(
            ["git", *args],
            cwd=repo_root,
            check=True,
            capture_output=True,
            text=True,
            env=strip_local_git_env(os.environ.copy()),
        )

    def test_parse_args_accepts_lean_flag(self) -> None:
        args = parse_args(["internal/api/ai_handler.go", "--pretty", "--lean"])
        self.assertEqual(args.paths, ["internal/api/ai_handler.go"])
        self.assertTrue(args.pretty)
        self.assertTrue(args.lean)

    def test_lookup_paths_reports_multiple_subsystems_for_shared_runtime_file(self) -> None:
        result = lookup_paths(["internal/api/resourceapi/resources.go"])
        impacted = {entry["subsystem"] for entry in result["impacted_subsystems"]}
        self.assertEqual(impacted, {"api-contracts", "unified-resources"})
        # Status evidence spans private sibling repositories and is audited by
        # canonical-private-governance. A public-only checkout must still be
        # able to exercise subsystem lookup without making this classification
        # assertion depend on which sibling checkouts happen to be present.
        self.assertIsInstance(result["status_audit_errors"], list)
        self.assertIn(
            result["control_plane"]["active_target"]["id"],
            {"v6-rc-cut", "v6-rc-stabilization", "v6-ga-promotion", "v6-product-lane-expansion", "v6-release-reliability"},
        )
        self.assertEqual(result["scope"]["control_plane_repo"], "pulse")
        self.assertEqual(result["status_summary"]["lane_count"], 24)

        file_entry = result["files"][0]
        matches = {match["subsystem"] for match in file_entry["matches"]}
        self.assertEqual(matches, {"api-contracts", "unified-resources"})
        self.assertEqual(
            file_entry["shared_ownership"]["subsystems"],
            ["api-contracts", "unified-resources"],
        )
        expected_lanes = {
            "api-contracts": "L6",
            "unified-resources": "L13",
        }
        for match in file_entry["matches"]:
            self.assertEqual(match["lane_context"]["lane_id"], expected_lanes[match["subsystem"]])
            self.assertEqual(match["lane_context"]["lane"]["id"], expected_lanes[match["subsystem"]])

    def test_lookup_paths_classifies_tests_without_runtime_matches(self) -> None:
        result = lookup_paths(["tests/example.spec.ts"])
        self.assertEqual(result["files"][0]["classification"], "test-or-fixture")
        self.assertEqual(result["files"][0]["matches"], [])

    def test_lookup_paths_reports_unowned_runtime_files(self) -> None:
        result = lookup_paths(["README.md"])
        self.assertEqual(result["unowned_runtime_files"], ["README.md"])

    def test_lookup_paths_assigns_action_planning_cli_to_api_contracts(self) -> None:
        result = lookup_paths(["pkg/pulsecli/actions.go", "pkg/pulsecli/root.go"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"api-contracts"},
        )

        for file_entry in result["files"]:
            self.assertEqual(file_entry["classification"], "runtime")
            self.assertEqual(
                {match["subsystem"] for match in file_entry["matches"]},
                {"api-contracts"},
            )
            match = file_entry["matches"][0]
            self.assertEqual(match["lane_context"]["lane_id"], "L6")
            self.assertEqual(
                match["verification_requirement"]["id"],
                "pulse-cli-action-planning-contract",
            )

    def test_lookup_paths_normalizes_cross_repo_absolute_runtime_paths(self) -> None:
        result = lookup_paths(
            [str(canonical_workspace_repos_root(REPO_ROOT) / "pulse-mobile" / "src/relay/client.ts")]
        )
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"relay-runtime"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["path"], "pulse-mobile:src/relay/client.ts")
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"relay-runtime"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(match["lane_context"]["lane_id"], "L7")
        self.assertEqual(match["verification_requirement"]["id"], "mobile-relay-runtime")

    def test_normalize_input_path_resolves_canonical_sibling_from_linked_worktree(self) -> None:
        with tempfile.TemporaryDirectory() as tmpdir:
            workspace = Path(tmpdir) / "workspace"
            repo_root = workspace / "repos" / "pulse"
            sibling_path = workspace / "repos" / "pulse-mobile" / "src" / "relay" / "client.ts"
            linked_worktree = workspace / ".worktrees" / "pulse-subsystem-lookup"
            repo_root.mkdir(parents=True)
            sibling_path.parent.mkdir(parents=True)
            sibling_path.write_text("export const relayClient = true;\n", encoding="utf-8")

            self.git(repo_root, "init")
            (repo_root / "README.md").write_text("pulse\n", encoding="utf-8")
            self.git(repo_root, "add", "README.md")
            self.git(
                repo_root,
                "-c",
                "user.name=Pulse Test",
                "-c",
                "user.email=pulse-test@example.invalid",
                "commit",
                "-m",
                "initial",
            )
            self.git(repo_root, "worktree", "add", "--detach", str(linked_worktree), "HEAD")

            with patch("subsystem_lookup.REPO_ROOT", linked_worktree):
                self.assertEqual(
                    normalize_input_path(str(sibling_path)),
                    "pulse-mobile:src/relay/client.ts",
                )

    def test_lookup_paths_normalizes_workspace_relative_cross_repo_runtime_paths(self) -> None:
        result = lookup_paths(["repos/pulse-pro/scripts/grandfathered_recurring_cutover_preview.py"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"cloud-paid"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["path"], "pulse-pro:scripts/grandfathered_recurring_cutover_preview.py")
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"cloud-paid"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(match["lane_context"]["lane_id"], "L3")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "legacy-grandfathering-cutover",
        )

    def test_lookup_paths_assigns_shared_tag_badges_to_frontend_primitives(self) -> None:
        result = lookup_paths(["frontend-modern/src/components/shared/TagBadges.tsx"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"frontend-primitives"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"frontend-primitives"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/frontend-primitives.md",
        )
        self.assertEqual(match["lane_context"]["lane_id"], "L8")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "shared-component-guardrails",
        )

    def test_lookup_paths_assigns_resource_detail_drawer_service_model_to_unified_resources(self) -> None:
        result = lookup_paths(
            ["frontend-modern/src/components/Infrastructure/resourceDetailDrawerServiceModel.ts"]
        )
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"unified-resources"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"unified-resources"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/unified-resources.md",
        )
        self.assertEqual(match["lane_context"]["lane_id"], "L13")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "resource-consumers",
        )
        self.assertIn(
            "frontend-modern/src/components/Infrastructure/__tests__/ResourceDetailDrawer.history.test.tsx",
            match["verification_requirement"]["exact_files"],
        )

    def test_lookup_paths_assigns_resource_detail_drawer_operational_model_to_unified_resources(self) -> None:
        result = lookup_paths(
            ["frontend-modern/src/components/Infrastructure/resourceDetailDrawerOperationalModel.ts"]
        )
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"unified-resources"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"unified-resources"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/unified-resources.md",
        )
        self.assertEqual(match["lane_context"]["lane_id"], "L13")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "resource-consumers",
        )
        self.assertIn(
            "frontend-modern/src/components/Infrastructure/__tests__/ResourceDetailDrawer.history.test.tsx",
            match["verification_requirement"]["exact_files"],
        )

    def test_lookup_paths_assigns_resource_detail_drawer_identity_model_to_unified_resources(self) -> None:
        result = lookup_paths(
            ["frontend-modern/src/components/Infrastructure/resourceDetailDrawerIdentityModel.ts"]
        )
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"unified-resources"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"unified-resources"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/unified-resources.md",
        )
        self.assertEqual(match["lane_context"]["lane_id"], "L13")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "resource-consumers",
        )
        self.assertIn(
            "frontend-modern/src/components/Infrastructure/__tests__/resourceDetailDrawerIdentityModel.test.ts",
            match["verification_requirement"]["exact_files"],
        )

    def test_lookup_paths_assigns_resource_detail_mappers_to_shared_infrastructure_hot_path(
        self,
    ) -> None:
        result = lookup_paths(
            ["frontend-modern/src/components/Infrastructure/resourceDetailMappers.ts"]
        )
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"performance-and-scalability", "unified-resources"},
        )

        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"performance-and-scalability", "unified-resources"},
        )
        self.assertEqual(
            file_entry["shared_ownership"]["subsystems"],
            ["performance-and-scalability", "unified-resources"],
        )

        matches_by_subsystem = {
            match["subsystem"]: match for match in file_entry["matches"]
        }
        performance_match = matches_by_subsystem["performance-and-scalability"]
        self.assertEqual(
            performance_match["contract"],
            "docs/release-control/v6/internal/subsystems/performance-and-scalability.md",
        )
        self.assertEqual(performance_match["lane_context"]["lane_id"], "L10")
        self.assertEqual(
            performance_match["verification_requirement"]["id"],
            "workloads-hot-path",
        )

        unified_resources_match = matches_by_subsystem["unified-resources"]
        self.assertEqual(
            unified_resources_match["contract"],
            "docs/release-control/v6/internal/subsystems/unified-resources.md",
        )
        self.assertEqual(unified_resources_match["lane_context"]["lane_id"], "L13")
        self.assertEqual(
            unified_resources_match["verification_requirement"]["id"],
            "resource-consumers",
        )
        self.assertIn(
            "frontend-modern/src/components/Infrastructure/__tests__/resourceDetailMappers.test.ts",
            unified_resources_match["verification_requirement"]["exact_files"],
        )

    def test_lookup_paths_assigns_resource_detail_drawer_discovery_model_to_unified_resources(self) -> None:
        result = lookup_paths(
            ["frontend-modern/src/components/Infrastructure/resourceDetailDiscoveryModel.ts"]
        )
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"unified-resources"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"unified-resources"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/unified-resources.md",
        )
        self.assertEqual(match["lane_context"]["lane_id"], "L13")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "resource-consumers",
        )
        self.assertIn(
            "frontend-modern/src/components/Infrastructure/__tests__/ResourceDetailDrawer.history.test.tsx",
            match["verification_requirement"]["exact_files"],
        )

    def test_lookup_paths_assigns_bulk_edit_dialog_to_alerts(self) -> None:
        result = lookup_paths(["frontend-modern/src/components/Alerts/BulkEditDialog.tsx"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"alerts"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual({match["subsystem"] for match in file_entry["matches"]}, {"alerts"})
        match = file_entry["matches"][0]
        self.assertEqual(match["contract"], "docs/release-control/v6/internal/subsystems/alerts.md")
        self.assertEqual(match["lane_context"]["lane_id"], "L6")
        self.assertEqual(match["verification_requirement"]["id"], "alerts-frontend-surface")
        self.assertIn(
            "frontend-modern/src/components/Alerts/__tests__/BulkEditDialog.test.tsx",
            match["verification_requirement"]["exact_files"],
        )

    def test_lookup_paths_assigns_thresholds_table_state_hook_to_alerts(self) -> None:
        result = lookup_paths(
            ["frontend-modern/src/features/alerts/thresholds/hooks/useThresholdsTableState.ts"]
        )
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"alerts"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual({match["subsystem"] for match in file_entry["matches"]}, {"alerts"})
        match = file_entry["matches"][0]
        self.assertEqual(match["contract"], "docs/release-control/v6/internal/subsystems/alerts.md")
        self.assertEqual(match["lane_context"]["lane_id"], "L6")
        self.assertEqual(match["verification_requirement"]["id"], "alerts-frontend-surface")
        self.assertIn(
            "frontend-modern/src/features/alerts/thresholds/hooks/__tests__/useThresholdsTableState.test.tsx",
            match["verification_requirement"]["exact_files"],
        )

    def test_lookup_paths_assigns_alert_overview_presentation_to_alerts(self) -> None:
        result = lookup_paths(["frontend-modern/src/utils/alertOverviewPresentation.ts"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"alerts"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual({match["subsystem"] for match in file_entry["matches"]}, {"alerts"})
        match = file_entry["matches"][0]
        self.assertEqual(match["contract"], "docs/release-control/v6/internal/subsystems/alerts.md")
        self.assertEqual(match["lane_context"]["lane_id"], "L6")
        self.assertEqual(match["verification_requirement"]["id"], "alerts-frontend-surface")
        self.assertIn(
            "frontend-modern/src/utils/__tests__/alertOverviewPresentation.test.ts",
            match["verification_requirement"]["exact_files"],
        )

    def test_lookup_paths_assigns_organization_billing_panel_to_cloud_paid(self) -> None:
        result = lookup_paths(["frontend-modern/src/components/Settings/OrganizationBillingPanel.tsx"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"cloud-paid"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"cloud-paid"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(match["contract"], "docs/release-control/v6/internal/subsystems/cloud-paid.md")
        self.assertEqual(match["lane_context"]["lane_id"], "L3")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "organization-billing-surface",
        )
        self.assertEqual(
            match["verification_requirement"]["exact_files"],
            ["frontend-modern/src/components/Settings/__tests__/OrganizationBillingPanel.test.tsx"],
        )

    def test_lookup_paths_assigns_organization_billing_state_owner_to_cloud_paid(self) -> None:
        result = lookup_paths(
            ["frontend-modern/src/components/Settings/useOrganizationBillingPanelState.ts"]
        )
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"cloud-paid"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"cloud-paid"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(match["contract"], "docs/release-control/v6/internal/subsystems/cloud-paid.md")
        self.assertEqual(match["lane_context"]["lane_id"], "L3")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "organization-billing-surface",
        )

    def test_lookup_paths_assigns_pro_license_state_owner_to_cloud_paid(self) -> None:
        result = lookup_paths(["frontend-modern/src/components/Settings/useProLicensePanelState.ts"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"cloud-paid"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"cloud-paid"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(match["contract"], "docs/release-control/v6/internal/subsystems/cloud-paid.md")
        self.assertEqual(match["lane_context"]["lane_id"], "L3")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "pro-license-surface",
        )

    def test_lookup_paths_assigns_pricing_handoff_to_cloud_paid(self) -> None:
        result = lookup_paths(["frontend-modern/src/pages/PricingHandoff.tsx"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"cloud-paid"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"cloud-paid"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(match["contract"], "docs/release-control/v6/internal/subsystems/cloud-paid.md")
        self.assertEqual(match["lane_context"]["lane_id"], "L3")
        self.assertEqual(match["verification_requirement"]["id"], "pricing-pages")

    def test_lookup_paths_assigns_self_hosted_plan_model_to_cloud_paid(self) -> None:
        result = lookup_paths(["frontend-modern/src/utils/selfHostedPlans.ts"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"cloud-paid"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"cloud-paid"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(match["contract"], "docs/release-control/v6/internal/subsystems/cloud-paid.md")
        self.assertEqual(match["lane_context"]["lane_id"], "L3")
        self.assertEqual(match["verification_requirement"]["id"], "commercial-plan-models")

    def test_lookup_paths_assigns_relay_settings_state_owner_to_cloud_paid(self) -> None:
        result = lookup_paths(["frontend-modern/src/components/Settings/useRelaySettingsPanelState.ts"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"cloud-paid"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"cloud-paid"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(match["contract"], "docs/release-control/v6/internal/subsystems/cloud-paid.md")
        self.assertEqual(match["lane_context"]["lane_id"], "L3")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "relay-frontend-surfaces",
        )

    def test_lookup_paths_reports_retired_dashboard_page_as_unowned(self) -> None:
        path = "frontend-modern/src/pages/Dashboard.tsx"
        result = lookup_paths([path])
        self.assertEqual(result["unowned_runtime_files"], [path])
        self.assertEqual(result["impacted_subsystems"], [])
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(file_entry["matches"], [])

    def test_lookup_paths_reports_retired_dashboard_widgets_as_unowned(self) -> None:
        path = "frontend-modern/src/features/dashboardOverview/dashboardWidgets.ts"
        result = lookup_paths([path])
        self.assertEqual(result["unowned_runtime_files"], [path])
        self.assertEqual(result["impacted_subsystems"], [])
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(file_entry["matches"], [])

    def test_lookup_paths_reports_retired_dashboard_overview_as_unowned(self) -> None:
        path = "frontend-modern/src/features/dashboardOverview/ProblemResourcesTable.tsx"
        result = lookup_paths([path])
        self.assertEqual(result["unowned_runtime_files"], [path])
        self.assertEqual(result["impacted_subsystems"], [])
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(file_entry["matches"], [])

    def test_lookup_paths_reports_retired_problem_resource_helper_as_unowned(self) -> None:
        path = "frontend-modern/src/utils/problemResourcePresentation.ts"
        result = lookup_paths([path])
        self.assertEqual(result["unowned_runtime_files"], [path])
        self.assertEqual(result["impacted_subsystems"], [])
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(file_entry["matches"], [])

    def test_lookup_paths_assigns_recovery_points_hook_to_storage_recovery(self) -> None:
        result = lookup_paths(["frontend-modern/src/hooks/useRecoveryPoints.ts"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"storage-recovery"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"storage-recovery"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(match["contract"], "docs/release-control/v6/internal/subsystems/storage-recovery.md")
        self.assertEqual(match["lane_context"]["lane_id"], "L15")
        self.assertEqual(match["verification_requirement"]["id"], "recovery-product-surface")

    def test_lookup_paths_reports_retired_dashboard_recovery_hook_as_unowned(self) -> None:
        path = "frontend-modern/src/hooks/useDashboardRecovery.ts"
        result = lookup_paths([path])
        self.assertEqual(result["unowned_runtime_files"], [path])
        self.assertEqual(result["impacted_subsystems"], [])
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(file_entry["matches"], [])

    def test_lookup_paths_reports_retired_dashboard_recovery_presentation_as_unowned(self) -> None:
        path = "frontend-modern/src/utils/dashboardRecoveryPresentation.ts"
        result = lookup_paths([path])
        self.assertEqual(result["unowned_runtime_files"], [path])
        self.assertEqual(result["impacted_subsystems"], [])
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(file_entry["matches"], [])

    def test_lookup_paths_reports_retired_dashboard_storage_presentation_as_unowned(self) -> None:
        path = "frontend-modern/src/utils/dashboardStoragePresentation.ts"
        result = lookup_paths([path])
        self.assertEqual(result["unowned_runtime_files"], [path])
        self.assertEqual(result["impacted_subsystems"], [])
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(file_entry["matches"], [])

    def test_lookup_paths_assigns_storage_surface_to_storage_recovery(self) -> None:
        # The legacy /storage route shell (pages/Storage.tsx) was retired
        # with the platform-first migration; storage is now exercised via
        # the embedded surface at components/Storage/Storage.tsx.
        result = lookup_paths(["frontend-modern/src/components/Storage/Storage.tsx"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"storage-recovery"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"storage-recovery"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/storage-recovery.md",
        )
        self.assertEqual(match["lane_context"]["lane_id"], "L15")
        self.assertEqual(match["verification_requirement"]["id"], "storage-product-surface")

    def test_lookup_paths_reports_retired_recovery_summary_presentation_as_unowned(self) -> None:
        path = "frontend-modern/src/utils/recoverySummaryPresentation.ts"
        result = lookup_paths([path])
        self.assertEqual(result["unowned_runtime_files"], [path])
        self.assertEqual(result["impacted_subsystems"], [])
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(file_entry["matches"], [])

    def test_lookup_paths_assigns_api_token_manager_to_api_contracts(self) -> None:
        result = lookup_paths(["frontend-modern/src/components/Settings/APITokenManager.tsx"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"api-contracts", "security-privacy"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"api-contracts", "security-privacy"},
        )
        api_match = next(match for match in file_entry["matches"] if match["subsystem"] == "api-contracts")
        self.assertEqual(api_match["contract"], "docs/release-control/v6/internal/subsystems/api-contracts.md")
        self.assertEqual(api_match["lane_context"]["lane_id"], "L6")
        self.assertEqual(
            api_match["verification_requirement"]["id"],
            "api-token-management-surface",
        )
        self.assertEqual(
            api_match["verification_requirement"]["exact_files"],
            [
                "frontend-modern/src/components/Settings/__tests__/APITokenManager.test.tsx",
                "frontend-modern/src/components/Settings/__tests__/settingsArchitecture.test.ts",
                "frontend-modern/src/components/shared/SharedPrimitives.guardrails.test.ts",
            ],
        )
        security_match = next(
            match for match in file_entry["matches"] if match["subsystem"] == "security-privacy"
        )
        self.assertEqual(
            security_match["contract"],
            "docs/release-control/v6/internal/subsystems/security-privacy.md",
        )
        self.assertEqual(security_match["lane_context"]["lane_id"], "L14")
        self.assertEqual(
            security_match["verification_requirement"]["id"],
            "security-settings-surfaces",
        )

    def test_lookup_paths_reports_security_client_as_shared_boundary(self) -> None:
        result = lookup_paths(["frontend-modern/src/api/security.ts"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"api-contracts", "security-privacy"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"api-contracts", "security-privacy"},
        )
        self.assertEqual(
            file_entry["shared_ownership"]["subsystems"],
            ["api-contracts", "security-privacy"],
        )
        expected = {
            "api-contracts": ("L6", "security-transport-contract"),
            "security-privacy": ("L14", "security-api-surface"),
        }
        for match in file_entry["matches"]:
            lane_id, requirement_id = expected[match["subsystem"]]
            self.assertEqual(match["lane_context"]["lane_id"], lane_id)
            self.assertEqual(match["verification_requirement"]["id"], requirement_id)

    def test_lookup_paths_reports_security_handler_as_shared_boundary(self) -> None:
        result = lookup_paths(["internal/api/security.go"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"api-contracts", "security-privacy"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"api-contracts", "security-privacy"},
        )
        expected = {
            "api-contracts": ("L6", "security-transport-contract"),
            "security-privacy": ("L14", "security-api-surface"),
        }
        for match in file_entry["matches"]:
            lane_id, requirement_id = expected[match["subsystem"]]
            self.assertEqual(match["lane_context"]["lane_id"], lane_id)
            self.assertEqual(match["verification_requirement"]["id"], requirement_id)

    def test_lookup_paths_reports_security_tokens_handler_as_shared_boundary(self) -> None:
        result = lookup_paths(["internal/api/security_tokens.go"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"api-contracts", "security-privacy"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"api-contracts", "security-privacy"},
        )
        expected = {
            "api-contracts": ("L6", "security-transport-contract"),
            "security-privacy": ("L14", "security-api-surface"),
        }
        for match in file_entry["matches"]:
            lane_id, requirement_id = expected[match["subsystem"]]
            self.assertEqual(match["lane_context"]["lane_id"], lane_id)
            self.assertEqual(match["verification_requirement"]["id"], requirement_id)

    def test_lookup_paths_reports_system_settings_handler_as_shared_boundary(self) -> None:
        result = lookup_paths(["internal/api/system_settings.go"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"api-contracts", "security-privacy"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"api-contracts", "security-privacy"},
        )
        expected = {
            "api-contracts": ("L6", "security-transport-contract"),
            "security-privacy": ("L14", "security-api-surface"),
        }
        for match in file_entry["matches"]:
            lane_id, requirement_id = expected[match["subsystem"]]
            self.assertEqual(match["lane_context"]["lane_id"], lane_id)
            self.assertEqual(match["verification_requirement"]["id"], requirement_id)

    def test_lookup_paths_reports_ai_frontend_client_as_shared_boundary(self) -> None:
        result = lookup_paths(["frontend-modern/src/api/ai.ts"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"ai-runtime", "api-contracts"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"ai-runtime", "api-contracts"},
        )
        self.assertEqual(
            file_entry["shared_ownership"]["subsystems"],
            ["ai-runtime", "api-contracts"],
        )
        expected = {
            "ai-runtime": ("L6", "ai-api-surface"),
            "api-contracts": ("L6", "frontend-api-clients"),
        }
        for match in file_entry["matches"]:
            lane_id, requirement_id = expected[match["subsystem"]]
            self.assertEqual(match["lane_context"]["lane_id"], lane_id)
            self.assertEqual(match["verification_requirement"]["id"], requirement_id)

    def test_lookup_paths_reports_workflow_prompts_client_as_shared_boundary(self) -> None:
        result = lookup_paths(["frontend-modern/src/api/workflowPrompts.ts"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"ai-runtime", "api-contracts"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"ai-runtime", "api-contracts"},
        )
        self.assertEqual(
            file_entry["shared_ownership"]["subsystems"],
            ["ai-runtime", "api-contracts"],
        )
        expected = {
            "ai-runtime": ("L6", "ai-api-surface"),
            "api-contracts": ("L6", "frontend-api-clients"),
        }
        for match in file_entry["matches"]:
            lane_id, requirement_id = expected[match["subsystem"]]
            self.assertEqual(match["lane_context"]["lane_id"], lane_id)
            self.assertEqual(match["verification_requirement"]["id"], requirement_id)

    def test_lookup_paths_reports_agent_profiles_client_as_shared_boundary(self) -> None:
        result = lookup_paths(["frontend-modern/src/api/agentProfiles.ts"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"agent-lifecycle", "api-contracts"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"agent-lifecycle", "api-contracts"},
        )
        self.assertEqual(
            file_entry["shared_ownership"]["subsystems"],
            ["agent-lifecycle", "api-contracts"],
        )
        expected = {
            "agent-lifecycle": ("L16", "agent-profiles-surface"),
            "api-contracts": ("L6", "agent-profiles-client-contract"),
        }
        for match in file_entry["matches"]:
            lane_id, requirement_id = expected[match["subsystem"]]
            self.assertEqual(match["lane_context"]["lane_id"], lane_id)
            self.assertEqual(match["verification_requirement"]["id"], requirement_id)

    def test_lookup_paths_reports_nodes_client_as_shared_boundary(self) -> None:
        result = lookup_paths(["frontend-modern/src/api/nodes.ts"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"agent-lifecycle", "api-contracts"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"agent-lifecycle", "api-contracts"},
        )
        self.assertEqual(
            file_entry["shared_ownership"]["subsystems"],
            ["agent-lifecycle", "api-contracts"],
        )
        expected = {
            "agent-lifecycle": ("L16", "proxmox-lifecycle-client-surface"),
            "api-contracts": ("L6", "proxmox-node-client-contract"),
        }
        for match in file_entry["matches"]:
            lane_id, requirement_id = expected[match["subsystem"]]
            self.assertEqual(match["lane_context"]["lane_id"], lane_id)
            self.assertEqual(match["verification_requirement"]["id"], requirement_id)

    def test_lookup_paths_reports_updates_client_as_shared_boundary(self) -> None:
        result = lookup_paths(["frontend-modern/src/api/updates.ts"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"deployment-installability", "api-contracts"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"deployment-installability", "api-contracts"},
        )
        self.assertEqual(
            file_entry["shared_ownership"]["subsystems"],
            ["api-contracts", "deployment-installability"],
        )
        expected = {
            "deployment-installability": ("L1", "updates-api-surface"),
            "api-contracts": ("L6", "update-transport-contract"),
        }
        for match in file_entry["matches"]:
            lane_id, requirement_id = expected[match["subsystem"]]
            self.assertEqual(match["lane_context"]["lane_id"], lane_id)
            self.assertEqual(match["verification_requirement"]["id"], requirement_id)

    def test_lookup_paths_reports_updates_handler_as_shared_boundary(self) -> None:
        result = lookup_paths(["internal/api/updates.go"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"deployment-installability", "api-contracts"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"deployment-installability", "api-contracts"},
        )
        self.assertEqual(
            file_entry["shared_ownership"]["subsystems"],
            ["api-contracts", "deployment-installability"],
        )
        expected = {
            "deployment-installability": ("L1", "updates-api-surface"),
            "api-contracts": ("L6", "update-transport-contract"),
        }
        for match in file_entry["matches"]:
            lane_id, requirement_id = expected[match["subsystem"]]
            self.assertEqual(match["lane_context"]["lane_id"], lane_id)
            self.assertEqual(match["verification_requirement"]["id"], requirement_id)

    def test_lookup_paths_reports_frontend_install_helper_as_shared_boundary(self) -> None:
        result = lookup_paths(["frontend-modern/src/utils/agentInstallCommand.ts"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"agent-lifecycle", "api-contracts"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"agent-lifecycle", "api-contracts"},
        )
        self.assertEqual(
            file_entry["shared_ownership"]["subsystems"],
            ["agent-lifecycle", "api-contracts"],
        )
        expected = {
            "agent-lifecycle": ("L16", "frontend-install-command-helper"),
            "api-contracts": ("L6", "frontend-install-command-helper"),
        }
        for match in file_entry["matches"]:
            lane_id, requirement_id = expected[match["subsystem"]]
            self.assertEqual(match["lane_context"]["lane_id"], lane_id)
            self.assertEqual(match["verification_requirement"]["id"], requirement_id)

    def test_lookup_paths_assigns_setup_completion_panel_to_agent_lifecycle(self) -> None:
        result = lookup_paths(["frontend-modern/src/components/SetupWizard/SetupCompletionPanel.tsx"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"agent-lifecycle"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"agent-lifecycle"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/agent-lifecycle.md",
        )
        self.assertEqual(match["lane_context"]["lane_id"], "L16")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "setup-completion-install-surface",
        )
        self.assertEqual(
            match["verification_requirement"]["exact_files"],
            [
                "frontend-modern/src/components/SetupWizard/__tests__/SetupCompletionPanel.guardrails.test.ts"
            ],
        )

    def test_lookup_paths_assigns_agent_profiles_panel_to_agent_lifecycle(self) -> None:
        result = lookup_paths(["frontend-modern/src/components/Settings/AgentProfilesPanel.tsx"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"agent-lifecycle"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"agent-lifecycle"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/agent-lifecycle.md",
        )
        self.assertEqual(match["lane_context"]["lane_id"], "L16")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "agent-profiles-surface",
        )
        self.assertEqual(
            match["verification_requirement"]["exact_files"],
            [
                "frontend-modern/src/api/__tests__/agentProfiles.test.ts",
                "frontend-modern/src/components/Settings/__tests__/AgentProfilesPanel.test.tsx",
                "frontend-modern/src/components/shared/SharedPrimitives.guardrails.test.ts",
                "frontend-modern/src/utils/__tests__/agentProfilesPresentation.test.ts",
            ],
        )

    def test_lookup_paths_assigns_agent_profiles_presentation_to_agent_lifecycle(self) -> None:
        result = lookup_paths(["frontend-modern/src/utils/agentProfilesPresentation.ts"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"agent-lifecycle"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"agent-lifecycle"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/agent-lifecycle.md",
        )
        self.assertEqual(match["lane_context"]["lane_id"], "L16")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "agent-profiles-surface",
        )
        self.assertEqual(
            match["verification_requirement"]["exact_files"],
            [
                "frontend-modern/src/api/__tests__/agentProfiles.test.ts",
                "frontend-modern/src/components/Settings/__tests__/AgentProfilesPanel.test.tsx",
                "frontend-modern/src/components/shared/SharedPrimitives.guardrails.test.ts",
                "frontend-modern/src/utils/__tests__/agentProfilesPresentation.test.ts",
            ],
        )

    def test_lookup_paths_assigns_connections_table_model_to_agent_lifecycle(self) -> None:
        result = lookup_paths(
            ["frontend-modern/src/components/Settings/connectionsTableModel.ts"]
        )
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"agent-lifecycle"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"agent-lifecycle"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/agent-lifecycle.md",
        )
        self.assertEqual(match["lane_context"]["lane_id"], "L16")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "systems-ledger-workspace-surface",
        )
        self.assertEqual(
            match["verification_requirement"]["exact_files"],
            CONNECTIONS_LEDGER_WORKSPACE_EXACT_FILES,
        )

    def test_lookup_paths_reports_agent_install_backend_as_shared_boundary(self) -> None:
        result = lookup_paths(["internal/api/agent_install_command_shared.go"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"agent-lifecycle", "api-contracts"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"agent-lifecycle", "api-contracts"},
        )
        self.assertEqual(
            file_entry["shared_ownership"]["subsystems"],
            ["agent-lifecycle", "api-contracts"],
        )
        expected = {
            "agent-lifecycle": ("L16", "agent-install-api-surface"),
            "api-contracts": ("L6", "agent-install-backend-contract"),
        }
        for match in file_entry["matches"]:
            lane_id, requirement_id = expected[match["subsystem"]]
            self.assertEqual(match["lane_context"]["lane_id"], lane_id)
            self.assertEqual(match["verification_requirement"]["id"], requirement_id)

    def test_lookup_paths_assigns_internal_ai_runtime_to_ai_runtime(self) -> None:
        result = lookup_paths(["internal/ai/intelligence.go"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"ai-runtime"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"ai-runtime"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(match["contract"], "docs/release-control/v6/internal/subsystems/ai-runtime.md")
        self.assertEqual(match["lane_context"]["lane_id"], "L6")
        self.assertEqual(match["verification_requirement"]["id"], "ai-runtime-engine")
        self.assertEqual(match["verification_requirement"]["test_prefixes"], ["internal/ai/"])

    def test_lookup_paths_assigns_internal_ai_config_to_ai_runtime(self) -> None:
        result = lookup_paths(["internal/config/ai.go"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"ai-runtime"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"ai-runtime"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(match["contract"], "docs/release-control/v6/internal/subsystems/ai-runtime.md")
        self.assertEqual(match["lane_context"]["lane_id"], "L6")
        self.assertEqual(match["verification_requirement"]["id"], "ai-runtime-config")
        self.assertEqual(
            match["verification_requirement"]["exact_files"],
            [
                "internal/config/ai_config_test.go",
                "internal/config/patrol_autopilot_persistence_test.go",
            ],
        )

    def test_endpoint_budget_lookup_uses_middleware_proofs(self) -> None:
        result = lookup_paths(["internal/api/rate_limit_config.go"])
        self.assertEqual(result["unowned_runtime_files"], [])
        matches = result["files"][0]["matches"]
        self.assertEqual([entry["subsystem"] for entry in matches], ["api-contracts"])
        requirement = matches[0]["verification_requirement"]
        self.assertEqual(requirement["id"], "endpoint-rate-budgets")
        self.assertEqual(requirement["exact_files"], [
            "internal/api/rate_limit_config_test.go",
            "internal/api/rate_limit_journey_budget_test.go",
        ])

    def test_lookup_paths_accepts_docker_action_api_proofs(self) -> None:
        result = lookup_paths(["internal/api/docker_container_action_executor.go"])
        self.assertEqual(result["unowned_runtime_files"], [])

        matches = {
            match["subsystem"]: match["verification_requirement"]
            for match in result["files"][0]["matches"]
        }
        requirement = matches["api-contracts"]
        self.assertEqual(requirement["id"], "backend-payload-contracts")
        self.assertIn(
            "internal/api/docker_container_action_executor_test.go",
            requirement["exact_files"],
        )
        self.assertIn(
            "internal/api/docker_container_action_result_test.go",
            requirement["exact_files"],
        )

    def test_lookup_paths_selects_dedicated_patrol_autopilot_proof(self) -> None:
        result = lookup_paths(
            [
                "internal/api/ai_handlers.go",
                "internal/config/patrol_autopilot_persistence.go",
                "internal/unifiedresources/patrol_autopilot.go",
            ]
        )
        self.assertEqual(result["unowned_runtime_files"], [])

        api_matches = {
            match["subsystem"]: match["verification_requirement"]
            for match in result["files"][0]["matches"]
        }
        self.assertEqual(set(api_matches), {"ai-runtime", "api-contracts"})
        self.assertEqual(api_matches["ai-runtime"]["id"], "ai-api-surface")
        self.assertEqual(api_matches["api-contracts"]["id"], "backend-payload-contracts")
        self.assertIn(
            "internal/api/patrol_autopilot_test.go",
            api_matches["ai-runtime"]["exact_files"],
        )
        self.assertIn(
            "internal/api/patrol_autopilot_test.go",
            api_matches["api-contracts"]["exact_files"],
        )

        config_match = result["files"][1]["matches"][0]
        self.assertEqual(config_match["subsystem"], "ai-runtime")
        self.assertEqual(config_match["verification_requirement"]["id"], "ai-runtime-config")
        self.assertIn(
            "internal/config/patrol_autopilot_persistence_test.go",
            config_match["verification_requirement"]["exact_files"],
        )

        unified_match = result["files"][2]["matches"][0]
        self.assertEqual(unified_match["subsystem"], "unified-resources")
        self.assertEqual(
            unified_match["verification_requirement"]["id"],
            "patrol-autopilot-runtime",
        )
        self.assertEqual(
            unified_match["verification_requirement"]["exact_files"],
            ["internal/unifiedresources/patrol_autopilot_test.go"],
        )

    def test_lookup_paths_reports_notification_client_as_shared_boundary(self) -> None:
        result = lookup_paths(["frontend-modern/src/api/notifications.ts"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"api-contracts", "notifications"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"api-contracts", "notifications"},
        )
        self.assertEqual(
            file_entry["shared_ownership"]["subsystems"],
            ["api-contracts", "notifications"],
        )
        expected = {
            "api-contracts": ("L6", "frontend-api-clients"),
            "notifications": ("L6", "notifications-api-surface"),
        }
        for match in file_entry["matches"]:
            lane_id, requirement_id = expected[match["subsystem"]]
            self.assertEqual(match["lane_context"]["lane_id"], lane_id)
            self.assertEqual(match["verification_requirement"]["id"], requirement_id)

    def test_lookup_paths_reports_unified_agent_backend_as_shared_boundary(self) -> None:
        result = lookup_paths(["internal/api/unified_agent.go"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"agent-lifecycle", "api-contracts"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"agent-lifecycle", "api-contracts"},
        )
        self.assertEqual(
            file_entry["shared_ownership"]["subsystems"],
            ["agent-lifecycle", "api-contracts"],
        )
        expected = {
            "agent-lifecycle": ("L16", "agent-install-api-surface"),
            "api-contracts": ("L6", "agent-install-backend-contract"),
        }
        for match in file_entry["matches"]:
            lane_id, requirement_id = expected[match["subsystem"]]
            self.assertEqual(match["lane_context"]["lane_id"], lane_id)
            self.assertEqual(match["verification_requirement"]["id"], requirement_id)

    def test_lookup_paths_reports_pulse_mcp_adapter_as_shared_boundary(self) -> None:
        result = lookup_paths(["cmd/pulse-mcp", "cmd/pulse-mcp/session_policy.go"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"ai-runtime", "api-contracts"},
        )

        directory_entry = result["files"][0]
        self.assertEqual(directory_entry["classification"], "runtime")
        self.assertIsNone(directory_entry["shared_ownership"])

        expected = {
            "ai-runtime": ("L6", "pulse-mcp-adapter"),
            "api-contracts": ("L6", "pulse-mcp-manifest-adapter"),
        }
        for file_entry in result["files"]:
            self.assertEqual(file_entry["classification"], "runtime")
            self.assertEqual(
                {match["subsystem"] for match in file_entry["matches"]},
                {"ai-runtime", "api-contracts"},
            )
            for match in file_entry["matches"]:
                lane_id, requirement_id = expected[match["subsystem"]]
                self.assertEqual(match["lane_context"]["lane_id"], lane_id)
                self.assertEqual(match["verification_requirement"]["id"], requirement_id)

    def test_lookup_paths_reports_config_setup_backend_as_shared_boundary(self) -> None:
        result = lookup_paths(["internal/api/configapi/config_setup_handlers.go"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"agent-lifecycle", "api-contracts"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"agent-lifecycle", "api-contracts"},
        )
        self.assertEqual(
            file_entry["shared_ownership"]["subsystems"],
            ["agent-lifecycle", "api-contracts"],
        )
        expected = {
            "agent-lifecycle": ("L16", "agent-install-api-surface"),
            "api-contracts": ("L6", "agent-install-backend-contract"),
        }
        for match in file_entry["matches"]:
            lane_id, requirement_id = expected[match["subsystem"]]
            self.assertEqual(match["lane_context"]["lane_id"], lane_id)
            self.assertEqual(match["verification_requirement"]["id"], requirement_id)

    def test_lookup_paths_assigns_install_script_to_shared_installer_subsystems(self) -> None:
        result = lookup_paths(["scripts/install.sh"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"agent-lifecycle", "deployment-installability"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"agent-lifecycle", "deployment-installability"},
        )
        by_subsystem = {match["subsystem"]: match for match in file_entry["matches"]}

        match = by_subsystem["agent-lifecycle"]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/agent-lifecycle.md",
        )
        self.assertEqual(match["lane_context"]["lane_id"], "L16")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "unified-agent-installer-runtime",
        )
        self.assertEqual(
            match["verification_requirement"]["exact_files"],
            [
                "scripts/installtests/agent_state_dir_lifecycle_test.go",
                "scripts/installtests/install_sh_test.go",
                "scripts/installtests/safe_profile_migration_test.go",
            ],
        )

        match = by_subsystem["deployment-installability"]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/deployment-installability.md",
        )
        self.assertEqual(match["lane_context"]["lane_id"], "L1")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "shell-installer-runtime",
        )
        self.assertEqual(
            match["verification_requirement"]["exact_files"],
            [
                "scripts/installtests/agent_state_dir_lifecycle_test.go",
                "scripts/installtests/install_sh_test.go",
                "scripts/installtests/safe_profile_migration_test.go",
            ],
        )

    def test_lookup_paths_assigns_docker_entrypoint_to_monitoring(self) -> None:
        result = lookup_paths(["docker-entrypoint.sh"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"monitoring"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"monitoring"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/monitoring.md",
        )
        self.assertEqual(match["lane_context"]["lane_id"], "L13")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "container-entrypoint-runtime",
        )
        self.assertEqual(
            match["verification_requirement"]["exact_files"],
            ["scripts/installtests/docker_entrypoint_test.go"],
        )

    def test_lookup_paths_assigns_relay_client_to_relay_runtime(self) -> None:
        result = lookup_paths(["internal/relay/client.go"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"relay-runtime"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"relay-runtime"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/relay-runtime.md",
        )
        self.assertEqual(match["lane_context"]["lane_id"], "L7")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "relay-client-runtime",
        )
        self.assertEqual(
            match["verification_requirement"]["exact_files"],
            [
                "internal/relay/client_test.go",
                "internal/relay/config_env_test.go",
                "internal/relay/encryption_test.go",
                "internal/relay/protocol_test.go",
                "internal/relay/push_test.go",
            ],
        )

    def test_lookup_paths_assigns_relay_directory_root_to_relay_runtime(self) -> None:
        result = lookup_paths(["internal/relay"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"relay-runtime"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"relay-runtime"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/relay-runtime.md",
        )
        self.assertEqual(match["verification_requirement"]["id"], "relay-client-runtime")

    def test_lookup_paths_assigns_relay_config_persistence_to_relay_runtime(self) -> None:
        result = lookup_paths(["internal/config/persistence_relay.go"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"relay-runtime"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"relay-runtime"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/relay-runtime.md",
        )
        self.assertEqual(match["lane_context"]["lane_id"], "L7")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "relay-config-persistence",
        )
        self.assertEqual(
            match["verification_requirement"]["exact_files"],
            ["internal/config/persistence_relay_test.go"],
        )

    def test_lookup_paths_assigns_metrics_directory_root_to_performance_and_scalability(self) -> None:
        result = lookup_paths(["pkg/metrics"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"performance-and-scalability"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"performance-and-scalability"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/performance-and-scalability.md",
        )
        self.assertEqual(
            match["verification_requirement"]["id"],
            "metrics-store-hot-paths",
        )
        self.assertIn(
            "pkg/metrics/store_additional_test.go",
            match["verification_requirement"]["exact_files"],
        )

    def test_lookup_paths_assigns_workloads_guest_row_runtime_to_performance_and_scalability(self) -> None:
        result = lookup_paths(
            [
                "frontend-modern/src/components/Workloads/GuestRow.tsx",
                "frontend-modern/src/components/Workloads/GuestRowCells.tsx",
                "frontend-modern/src/components/Workloads/guestRowModel.tsx",
                "frontend-modern/src/components/Workloads/useGuestRowState.ts",
            ]
        )
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"performance-and-scalability"},
        )
        for file_entry in result["files"]:
            self.assertEqual(file_entry["classification"], "runtime")
            self.assertEqual(
                {match["subsystem"] for match in file_entry["matches"]},
                {"performance-and-scalability"},
            )
            match = file_entry["matches"][0]
            self.assertEqual(
                match["contract"],
                "docs/release-control/v6/internal/subsystems/performance-and-scalability.md",
            )
            self.assertEqual(match["lane_context"]["lane_id"], "L10")
            self.assertEqual(
                match["verification_requirement"]["id"],
                "workloads-hot-path",
            )

    def test_lookup_paths_assigns_workloads_guest_metadata_runtime_to_performance_and_scalability(self) -> None:
        result = lookup_paths(
            ["frontend-modern/src/components/Workloads/useWorkloadGuestMetadataState.ts"]
        )
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"performance-and-scalability"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"performance-and-scalability"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/performance-and-scalability.md",
        )
        self.assertEqual(
            match["verification_requirement"]["id"],
            "workloads-hot-path",
        )

    def test_lookup_paths_assigns_workload_route_runtime_to_performance_and_scalability(
        self,
    ) -> None:
        result = lookup_paths(
            [
                "frontend-modern/src/components/Workloads/workloadFilterConfigModel.ts",
                "frontend-modern/src/components/Workloads/workloadRouteModel.ts",
                "frontend-modern/src/components/Workloads/workloadRouteStateModel.ts",
                "frontend-modern/src/components/Workloads/workloadUrlSyncModel.ts",
                "frontend-modern/src/components/Workloads/useWorkloadFilterOptions.ts",
                "frontend-modern/src/components/Workloads/useWorkloadRouteState.ts",
                "frontend-modern/src/components/Workloads/useWorkloadUrlSync.ts",
            ]
        )
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"performance-and-scalability"},
        )
        for file_entry in result["files"]:
            self.assertEqual(file_entry["classification"], "runtime")
            self.assertEqual(
                {match["subsystem"] for match in file_entry["matches"]},
                {"performance-and-scalability"},
            )
            match = file_entry["matches"][0]
            self.assertEqual(
                match["contract"],
                "docs/release-control/v6/internal/subsystems/performance-and-scalability.md",
            )
            self.assertEqual(
                match["verification_requirement"]["id"],
                "workloads-hot-path",
            )

    def test_lookup_paths_assigns_workloads_selection_model_runtime_to_performance_and_scalability(
        self,
    ) -> None:
        result = lookup_paths(
            [
                "frontend-modern/src/components/Workloads/workloadSelectionModel.ts",
                "frontend-modern/src/components/Workloads/useWorkloadSelectionState.ts",
            ]
        )
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"performance-and-scalability"},
        )
        for file_entry in result["files"]:
            self.assertEqual(file_entry["classification"], "runtime")
            self.assertEqual(
                {match["subsystem"] for match in file_entry["matches"]},
                {"performance-and-scalability"},
            )
            match = file_entry["matches"][0]
            self.assertEqual(
                match["contract"],
                "docs/release-control/v6/internal/subsystems/performance-and-scalability.md",
            )
            self.assertEqual(
                match["verification_requirement"]["id"],
                "workloads-hot-path",
            )

    def test_lookup_paths_assigns_workload_table_runtime_to_performance_and_scalability(
        self,
    ) -> None:
        result = lookup_paths(
            ["frontend-modern/src/components/Workloads/WorkloadsTable.tsx"]
        )
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"performance-and-scalability"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"performance-and-scalability"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/performance-and-scalability.md",
        )
        self.assertEqual(
            match["verification_requirement"]["id"],
            "workloads-hot-path",
        )

    def test_lookup_paths_assigns_workload_panel_runtime_to_performance_and_scalability(
        self,
    ) -> None:
        result = lookup_paths(["frontend-modern/src/components/Workloads/WorkloadPanel.tsx"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"performance-and-scalability"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"performance-and-scalability"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/performance-and-scalability.md",
        )
        self.assertEqual(
            match["verification_requirement"]["id"],
            "workloads-hot-path",
        )

    def test_lookup_paths_assigns_workload_header_runtime_to_performance_and_scalability(
        self,
    ) -> None:
        result = lookup_paths(
            ["frontend-modern/src/components/Workloads/WorkloadTableHeader.tsx"]
        )
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"performance-and-scalability"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"performance-and-scalability"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/performance-and-scalability.md",
        )
        self.assertEqual(
            match["verification_requirement"]["id"],
            "workloads-hot-path",
        )

    def test_lookup_paths_assigns_workloads_selection_state_runtime_to_performance_and_scalability(
        self,
    ) -> None:
        result = lookup_paths(
            ["frontend-modern/src/components/Workloads/useWorkloadSelectionState.ts"]
        )
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"performance-and-scalability"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"performance-and-scalability"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/performance-and-scalability.md",
        )
        self.assertEqual(
            match["verification_requirement"]["id"],
            "workloads-hot-path",
        )

    def test_lookup_paths_assigns_workload_url_sync_runtime_to_performance_and_scalability(
        self,
    ) -> None:
        result = lookup_paths(
            ["frontend-modern/src/components/Workloads/useWorkloadUrlSync.ts"]
        )
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"performance-and-scalability"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"performance-and-scalability"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/performance-and-scalability.md",
        )
        self.assertEqual(
            match["verification_requirement"]["id"],
            "workloads-hot-path",
        )

    def test_lookup_paths_assigns_workload_derived_state_runtime_to_performance_and_scalability(
        self,
    ) -> None:
        result = lookup_paths(
            ["frontend-modern/src/components/Workloads/useWorkloadsDerivedState.ts"]
        )
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"performance-and-scalability"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"performance-and-scalability"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/performance-and-scalability.md",
        )
        self.assertEqual(
            match["verification_requirement"]["id"],
            "workloads-hot-path",
        )

    def test_lookup_paths_assigns_workload_viewport_sync_runtime_to_performance_and_scalability(
        self,
    ) -> None:
        result = lookup_paths(
            ["frontend-modern/src/components/Workloads/useWorkloadViewportSync.ts"]
        )
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"performance-and-scalability"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"performance-and-scalability"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/performance-and-scalability.md",
        )
        self.assertEqual(
            match["verification_requirement"]["id"],
            "workloads-hot-path",
        )

    def test_lookup_paths_assigns_workloads_controls_state_runtime_to_performance_and_scalability(
        self,
    ) -> None:
        result = lookup_paths(
            ["frontend-modern/src/components/Workloads/useWorkloadsControlsState.ts"]
        )
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"performance-and-scalability"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"performance-and-scalability"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/performance-and-scalability.md",
        )
        self.assertEqual(
            match["verification_requirement"]["id"],
            "workloads-hot-path",
        )

    def test_lookup_paths_assigns_workloads_grouped_windowing_runtime_to_performance_and_scalability(
        self,
    ) -> None:
        result = lookup_paths(
            ["frontend-modern/src/components/Workloads/useGroupedTableWindowing.ts"]
        )
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"performance-and-scalability"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"performance-and-scalability"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/performance-and-scalability.md",
        )
        self.assertEqual(match["lane_context"]["lane_id"], "L10")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "workloads-hot-path",
        )
        self.assertIn(
            "frontend-modern/src/components/Workloads/__tests__/useGroupedTableWindowing.test.ts",
            match["verification_requirement"]["exact_files"],
        )

    def test_lookup_paths_assigns_workloads_guest_drawer_runtime_to_performance_and_scalability(self) -> None:
        result = lookup_paths(
            [
                "frontend-modern/src/components/Workloads/GuestDrawer.tsx",
                "frontend-modern/src/components/Workloads/GuestDrawerOverview.tsx",
                "frontend-modern/src/components/Workloads/guestDrawerModel.ts",
                "frontend-modern/src/components/Workloads/useGuestDrawerState.ts",
            ]
        )
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"performance-and-scalability"},
        )
        for file_entry in result["files"]:
            self.assertEqual(file_entry["classification"], "runtime")
            self.assertEqual(
                {match["subsystem"] for match in file_entry["matches"]},
                {"performance-and-scalability"},
            )
            match = file_entry["matches"][0]
            self.assertEqual(
                match["contract"],
                "docs/release-control/v6/internal/subsystems/performance-and-scalability.md",
            )
            self.assertEqual(match["lane_context"]["lane_id"], "L10")

    def test_lookup_paths_assigns_workload_topology_runtime_to_performance_and_scalability(self) -> None:
        result = lookup_paths(
            [
                "frontend-modern/src/components/Workloads/workloadTopology.ts",
                "frontend-modern/src/components/Workloads/useGuestDrawerState.ts",
                "frontend-modern/src/components/Workloads/useGuestRowState.ts",
                "frontend-modern/src/components/Workloads/useWorkloadRouteState.ts",
                "frontend-modern/src/components/Workloads/useWorkloadsDerivedState.ts",
            ]
        )
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"performance-and-scalability"},
        )
        for file_entry in result["files"]:
            self.assertEqual(file_entry["classification"], "runtime")
            self.assertEqual(
                {match["subsystem"] for match in file_entry["matches"]},
                {"performance-and-scalability"},
            )
            match = file_entry["matches"][0]
            self.assertEqual(
                match["contract"],
                "docs/release-control/v6/internal/subsystems/performance-and-scalability.md",
            )
            self.assertEqual(match["lane_context"]["lane_id"], "L10")
            self.assertEqual(
                match["verification_requirement"]["id"],
                "workloads-hot-path",
            )

    def test_lookup_paths_assigns_workloads_disk_list_runtime_to_performance_and_scalability(self) -> None:
        result = lookup_paths(
            [
                "frontend-modern/src/components/Workloads/DiskList.tsx",
                "frontend-modern/src/components/Workloads/diskListModel.ts",
                "frontend-modern/src/components/Workloads/useDiskListState.ts",
            ]
        )
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"performance-and-scalability"},
        )
        for file_entry in result["files"]:
            self.assertEqual(file_entry["classification"], "runtime")
            self.assertEqual(
                {match["subsystem"] for match in file_entry["matches"]},
                {"performance-and-scalability"},
            )
            match = file_entry["matches"][0]
            self.assertEqual(
                match["contract"],
                "docs/release-control/v6/internal/subsystems/performance-and-scalability.md",
            )
            self.assertEqual(match["lane_context"]["lane_id"], "L10")
            self.assertEqual(
                match["verification_requirement"]["id"],
                "workloads-hot-path",
            )

    def test_lookup_paths_assigns_workloads_filter_runtime_to_performance_and_scalability(self) -> None:
        result = lookup_paths(
            [
                "frontend-modern/src/components/Workloads/WorkloadsFilter.tsx",
                "frontend-modern/src/components/Workloads/workloadsFilterModel.ts",
            ]
        )
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"performance-and-scalability"},
        )
        for file_entry in result["files"]:
            self.assertEqual(file_entry["classification"], "runtime")
            self.assertEqual(
                {match["subsystem"] for match in file_entry["matches"]},
                {"performance-and-scalability"},
            )
            match = file_entry["matches"][0]
            self.assertEqual(
                match["contract"],
                "docs/release-control/v6/internal/subsystems/performance-and-scalability.md",
            )
            self.assertEqual(match["lane_context"]["lane_id"], "L10")
            self.assertEqual(
                match["verification_requirement"]["id"],
                "workloads-hot-path",
            )

    def test_lookup_paths_assigns_workloads_threshold_slider_runtime_to_performance_and_scalability(self) -> None:
        result = lookup_paths(
            [
                "frontend-modern/src/components/Workloads/ThresholdSlider.tsx",
                "frontend-modern/src/components/Workloads/thresholdSliderModel.ts",
                "frontend-modern/src/components/Workloads/useThresholdSliderState.ts",
            ]
        )
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"performance-and-scalability"},
        )
        for file_entry in result["files"]:
            self.assertEqual(file_entry["classification"], "runtime")
            self.assertEqual(
                {match["subsystem"] for match in file_entry["matches"]},
                {"performance-and-scalability"},
            )
            match = file_entry["matches"][0]
            self.assertEqual(
                match["contract"],
                "docs/release-control/v6/internal/subsystems/performance-and-scalability.md",
            )
            self.assertEqual(match["lane_context"]["lane_id"], "L10")
            self.assertEqual(
                match["verification_requirement"]["id"],
                "workloads-hot-path",
            )

    def test_lookup_paths_assigns_threshold_slider_presentation_to_performance_and_scalability(
        self,
    ) -> None:
        result = lookup_paths(["frontend-modern/src/utils/thresholdSliderPresentation.ts"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"performance-and-scalability"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"performance-and-scalability"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/performance-and-scalability.md",
        )
        self.assertEqual(match["lane_context"]["lane_id"], "L10")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "workloads-hot-path",
        )

    def test_lookup_paths_assigns_workloads_stacked_disk_bar_runtime_to_performance_and_scalability(self) -> None:
        result = lookup_paths(
            [
                "frontend-modern/src/components/Workloads/StackedDiskBar.tsx",
                "frontend-modern/src/components/Workloads/stackedDiskBarModel.ts",
                "frontend-modern/src/components/Workloads/useStackedDiskBarState.ts",
            ]
        )
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"performance-and-scalability"},
        )
        for file_entry in result["files"]:
            self.assertEqual(file_entry["classification"], "runtime")
            self.assertEqual(
                {match["subsystem"] for match in file_entry["matches"]},
                {"performance-and-scalability"},
            )
            match = file_entry["matches"][0]
            self.assertEqual(
                match["contract"],
                "docs/release-control/v6/internal/subsystems/performance-and-scalability.md",
            )
            self.assertEqual(match["lane_context"]["lane_id"], "L10")
            self.assertEqual(
                match["verification_requirement"]["id"],
                "workloads-hot-path",
            )
            self.assertEqual(
                match["verification_requirement"]["id"],
                "workloads-hot-path",
            )

    def test_lookup_paths_assigns_workloads_stacked_memory_bar_runtime_to_performance_and_scalability(self) -> None:
        result = lookup_paths(
            [
                "frontend-modern/src/components/Workloads/StackedMemoryBar.tsx",
                "frontend-modern/src/components/Workloads/stackedMemoryBarModel.ts",
                "frontend-modern/src/components/Workloads/useStackedMemoryBarState.ts",
            ]
        )
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"performance-and-scalability"},
        )
        for file_entry in result["files"]:
            self.assertEqual(file_entry["classification"], "runtime")
            self.assertEqual(
                {match["subsystem"] for match in file_entry["matches"]},
                {"performance-and-scalability"},
            )
            match = file_entry["matches"][0]
            self.assertEqual(
                match["contract"],
                "docs/release-control/v6/internal/subsystems/performance-and-scalability.md",
            )
            self.assertEqual(match["lane_context"]["lane_id"], "L10")
            self.assertEqual(
                match["verification_requirement"]["id"],
                "workloads-hot-path",
            )

    def test_lookup_paths_assigns_workloads_metric_bar_runtime_to_performance_and_scalability(self) -> None:
        result = lookup_paths(
            [
                "frontend-modern/src/components/Workloads/MetricBar.tsx",
                "frontend-modern/src/components/Workloads/metricBarModel.ts",
                "frontend-modern/src/components/Workloads/useMetricBarState.ts",
            ]
        )
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"performance-and-scalability"},
        )
        for file_entry in result["files"]:
            self.assertEqual(file_entry["classification"], "runtime")
            self.assertEqual(
                {match["subsystem"] for match in file_entry["matches"]},
                {"performance-and-scalability"},
            )
            match = file_entry["matches"][0]
            self.assertEqual(
                match["contract"],
                "docs/release-control/v6/internal/subsystems/performance-and-scalability.md",
            )
            self.assertEqual(match["lane_context"]["lane_id"], "L10")
            self.assertEqual(
                match["verification_requirement"]["id"],
                "workloads-hot-path",
            )

    def test_lookup_paths_assigns_workloads_enhanced_cpu_bar_runtime_to_performance_and_scalability(self) -> None:
        result = lookup_paths(
            [
                "frontend-modern/src/components/Workloads/EnhancedCPUBar.tsx",
                "frontend-modern/src/components/Workloads/enhancedCpuBarModel.ts",
                "frontend-modern/src/components/Workloads/useEnhancedCPUBarState.ts",
            ]
        )
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"performance-and-scalability"},
        )
        for file_entry in result["files"]:
            self.assertEqual(file_entry["classification"], "runtime")
            self.assertEqual(
                {match["subsystem"] for match in file_entry["matches"]},
                {"performance-and-scalability"},
            )
            match = file_entry["matches"][0]
            self.assertEqual(
                match["contract"],
                "docs/release-control/v6/internal/subsystems/performance-and-scalability.md",
            )
            self.assertEqual(match["lane_context"]["lane_id"], "L10")
            self.assertEqual(
                match["verification_requirement"]["id"],
                "workloads-hot-path",
            )

    def test_lookup_paths_assigns_settings_page_shell_to_frontend_primitives(self) -> None:
        result = lookup_paths(["frontend-modern/src/components/Settings/SettingsPageShell.tsx"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"frontend-primitives"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"frontend-primitives"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/frontend-primitives.md",
        )
        self.assertEqual(match["lane_context"]["lane_id"], "L8")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "settings-shell-and-framing",
        )
        self.assertEqual(
            match["verification_requirement"]["exact_files"],
            [
                "frontend-modern/src/components/Settings/__tests__/AISettings.test.tsx",
                "frontend-modern/src/components/Settings/__tests__/dataHandlingPanelModel.test.ts",
                "frontend-modern/src/components/Settings/__tests__/patrolReadinessBanner.issue1640.test.ts",
                "frontend-modern/src/components/Settings/__tests__/settingsArchitecture.test.ts",
                "frontend-modern/src/components/Settings/__tests__/useAuditLogPanelState.test.tsx",
                "frontend-modern/src/components/Settings/__tests__/useSettingsNavigation.test.tsx",
            ],
        )

    def test_lookup_paths_assigns_settings_diagnostics_boundary_audit_to_frontend_primitives(
        self,
    ) -> None:
        result = lookup_paths(["frontend-modern/scripts/settings-diagnostics-boundary-audit.mjs"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"frontend-primitives"},
        )

        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"frontend-primitives"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/frontend-primitives.md",
        )
        self.assertEqual(match["lane_context"]["lane_id"], "L8")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "settings-diagnostics-boundary-audit",
        )

    def test_lookup_paths_assigns_settings_dialogs_to_frontend_primitives(self) -> None:
        result = lookup_paths(["frontend-modern/src/components/Settings/SettingsDialogs.tsx"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"frontend-primitives"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"frontend-primitives"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/frontend-primitives.md",
        )
        self.assertEqual(match["lane_context"]["lane_id"], "L8")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "settings-shell-and-framing",
        )
        self.assertEqual(
            match["verification_requirement"]["exact_files"],
            [
                "frontend-modern/src/components/Settings/__tests__/AISettings.test.tsx",
                "frontend-modern/src/components/Settings/__tests__/dataHandlingPanelModel.test.ts",
                "frontend-modern/src/components/Settings/__tests__/patrolReadinessBanner.issue1640.test.ts",
                "frontend-modern/src/components/Settings/__tests__/settingsArchitecture.test.ts",
                "frontend-modern/src/components/Settings/__tests__/useAuditLogPanelState.test.tsx",
                "frontend-modern/src/components/Settings/__tests__/useSettingsNavigation.test.tsx",
            ],
        )

    def test_lookup_paths_assigns_settings_shell_state_to_frontend_primitives(self) -> None:
        result = lookup_paths(["frontend-modern/src/components/Settings/useSettingsShellState.ts"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"frontend-primitives"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"frontend-primitives"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/frontend-primitives.md",
        )
        self.assertEqual(match["lane_context"]["lane_id"], "L8")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "settings-shell-and-framing",
        )
        self.assertEqual(
            match["verification_requirement"]["exact_files"],
            [
                "frontend-modern/src/components/Settings/__tests__/AISettings.test.tsx",
                "frontend-modern/src/components/Settings/__tests__/dataHandlingPanelModel.test.ts",
                "frontend-modern/src/components/Settings/__tests__/patrolReadinessBanner.issue1640.test.ts",
                "frontend-modern/src/components/Settings/__tests__/settingsArchitecture.test.ts",
                "frontend-modern/src/components/Settings/__tests__/useAuditLogPanelState.test.tsx",
                "frontend-modern/src/components/Settings/__tests__/useSettingsNavigation.test.tsx",
            ],
        )

    def test_lookup_paths_assigns_network_settings_panel_to_frontend_primitives(self) -> None:
        result = lookup_paths(["frontend-modern/src/components/Settings/NetworkSettingsPanel.tsx"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"frontend-primitives"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"frontend-primitives"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/frontend-primitives.md",
        )
        self.assertEqual(match["lane_context"]["lane_id"], "L8")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "settings-shell-and-framing",
        )
        self.assertEqual(
            match["verification_requirement"]["exact_files"],
            [
                "frontend-modern/src/components/Settings/__tests__/AISettings.test.tsx",
                "frontend-modern/src/components/Settings/__tests__/dataHandlingPanelModel.test.ts",
                "frontend-modern/src/components/Settings/__tests__/patrolReadinessBanner.issue1640.test.ts",
                "frontend-modern/src/components/Settings/__tests__/settingsArchitecture.test.ts",
                "frontend-modern/src/components/Settings/__tests__/useAuditLogPanelState.test.tsx",
                "frontend-modern/src/components/Settings/__tests__/useSettingsNavigation.test.tsx",
            ],
        )

    def test_lookup_paths_assigns_network_settings_model_to_frontend_primitives(self) -> None:
        result = lookup_paths(["frontend-modern/src/components/Settings/networkSettingsModel.ts"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"frontend-primitives"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"frontend-primitives"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/frontend-primitives.md",
        )
        self.assertEqual(match["lane_context"]["lane_id"], "L8")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "settings-shell-and-framing",
        )
        self.assertEqual(
            match["verification_requirement"]["exact_files"],
            [
                "frontend-modern/src/components/Settings/__tests__/AISettings.test.tsx",
                "frontend-modern/src/components/Settings/__tests__/dataHandlingPanelModel.test.ts",
                "frontend-modern/src/components/Settings/__tests__/patrolReadinessBanner.issue1640.test.ts",
                "frontend-modern/src/components/Settings/__tests__/settingsArchitecture.test.ts",
                "frontend-modern/src/components/Settings/__tests__/useAuditLogPanelState.test.tsx",
                "frontend-modern/src/components/Settings/__tests__/useSettingsNavigation.test.tsx",
            ],
        )

    def test_lookup_paths_assigns_security_auth_panel_to_frontend_primitives(self) -> None:
        result = lookup_paths(["frontend-modern/src/components/Settings/SecurityAuthPanel.tsx"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"frontend-primitives", "security-privacy"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"frontend-primitives", "security-privacy"},
        )
        match = next(match for match in file_entry["matches"] if match["subsystem"] == "frontend-primitives")
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/frontend-primitives.md",
        )
        self.assertEqual(match["lane_context"]["lane_id"], "L8")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "settings-shell-and-framing",
        )
        self.assertEqual(
            match["verification_requirement"]["exact_files"],
            [
                "frontend-modern/src/components/Settings/__tests__/AISettings.test.tsx",
                "frontend-modern/src/components/Settings/__tests__/dataHandlingPanelModel.test.ts",
                "frontend-modern/src/components/Settings/__tests__/patrolReadinessBanner.issue1640.test.ts",
                "frontend-modern/src/components/Settings/__tests__/settingsArchitecture.test.ts",
                "frontend-modern/src/components/Settings/__tests__/useAuditLogPanelState.test.tsx",
                "frontend-modern/src/components/Settings/__tests__/useSettingsNavigation.test.tsx",
            ],
        )
        security_match = next(
            match for match in file_entry["matches"] if match["subsystem"] == "security-privacy"
        )
        self.assertEqual(
            security_match["contract"],
            "docs/release-control/v6/internal/subsystems/security-privacy.md",
        )
        self.assertEqual(security_match["lane_context"]["lane_id"], "L14")
        self.assertEqual(
            security_match["verification_requirement"]["id"],
            "security-settings-surfaces",
        )

    def _assert_environment_lock_lookup(
        self, path: str, requirement_id: str, exact_files: list[str]
    ) -> None:
        result = lookup_paths([path])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"frontend-primitives"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"frontend-primitives"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/frontend-primitives.md",
        )
        self.assertEqual(match["lane_context"]["lane_id"], "L8")
        self.assertEqual(match["verification_requirement"]["id"], requirement_id)
        self.assertEqual(match["verification_requirement"]["exact_files"], exact_files)

    def test_lookup_paths_assigns_docker_runtime_settings_card_to_frontend_primitives(
        self,
    ) -> None:
        self._assert_environment_lock_lookup(
            "frontend-modern/src/components/Settings/DockerRuntimeSettingsCard.tsx",
            "settings-shell-and-framing",
            [
                "frontend-modern/src/components/Settings/__tests__/AISettings.test.tsx",
                "frontend-modern/src/components/Settings/__tests__/dataHandlingPanelModel.test.ts",
                "frontend-modern/src/components/Settings/__tests__/patrolReadinessBanner.issue1640.test.ts",
                "frontend-modern/src/components/Settings/__tests__/settingsArchitecture.test.ts",
                "frontend-modern/src/components/Settings/__tests__/useAuditLogPanelState.test.tsx",
                "frontend-modern/src/components/Settings/__tests__/useSettingsNavigation.test.tsx",
            ],
        )

    def test_lookup_paths_assigns_environment_lock_badge_to_frontend_primitives(self) -> None:
        self._assert_environment_lock_lookup(
            "frontend-modern/src/components/shared/EnvironmentLockBadge.tsx",
            "environment-lock-primitives",
            [
                "frontend-modern/src/utils/__tests__/environmentLockPresentation.test.ts",
            ],
        )

    def test_lookup_paths_assigns_environment_lock_presentation_to_frontend_primitives(
        self,
    ) -> None:
        self._assert_environment_lock_lookup(
            "frontend-modern/src/utils/environmentLockPresentation.ts",
            "environment-lock-primitives",
            [
                "frontend-modern/src/utils/__tests__/environmentLockPresentation.test.ts",
            ],
        )

    def test_lookup_paths_separates_transfer_and_recovery_overview_proofs(self) -> None:
        runtime_files = [
            "frontend-modern/src/components/Settings/BackupTransferDialogs.tsx",
            "frontend-modern/src/components/Settings/RecoverySettingsPanel.tsx",
            "frontend-modern/src/components/Settings/useBackupTransferFlow.ts",
        ]
        transfer_proofs = [
            "frontend-modern/src/components/Settings/__tests__/BackupTransferDialogs.test.tsx",
            "frontend-modern/src/components/Settings/__tests__/useBackupTransferFlow.test.ts",
        ]
        overview_proofs = [
            "frontend-modern/src/components/Settings/__tests__/RecoverySettingsPanel.test.tsx",
        ]
        result = lookup_paths(runtime_files)
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"frontend-primitives"},
        )
        self.assertEqual({item["path"] for item in result["files"]}, set(runtime_files))
        for file_entry in result["files"]:
            with self.subTest(runtime=file_entry["path"]):
                self.assertEqual(file_entry["classification"], "runtime")
                self.assertEqual(len(file_entry["matches"]), 1)
                match = file_entry["matches"][0]
                self.assertEqual(match["subsystem"], "frontend-primitives")
                self.assertEqual(match["contract"], "docs/release-control/v6/internal/subsystems/frontend-primitives.md")
                self.assertEqual(match["lane_context"]["lane_id"], "L8")
                is_overview = file_entry["path"].endswith("/RecoverySettingsPanel.tsx")
                self.assertEqual(
                    match["verification_requirement"]["id"],
                    "settings-recovery-overview" if is_overview else "settings-configuration-transfer",
                )
                self.assertEqual(
                    match["verification_requirement"]["exact_files"],
                    overview_proofs if is_overview else transfer_proofs,
                )
        requirements = result["impacted_subsystems"][0]["verification_requirements"]
        self.assertEqual(
            {item["id"] for item in requirements},
            {"settings-configuration-transfer", "settings-recovery-overview"},
        )

        # Reverse lookup must not advertise overview tests as transfer proof,
        # nor transfer tests as overview proof.
        proof_result = lookup_paths(transfer_proofs + overview_proofs)
        for file_entry in proof_result["files"]:
            with self.subTest(proof=file_entry["path"]):
                self.assertEqual(file_entry["classification"], "test-or-fixture")
                self.assertEqual(len(file_entry["matches"]), 1)
                self.assertEqual(
                    file_entry["matches"][0]["verification_requirement"]["id"],
                    "settings-recovery-overview"
                    if file_entry["path"] in overview_proofs
                    else "settings-configuration-transfer",
                )

    def test_lookup_paths_assigns_remaining_settings_shell_panels_to_frontend_primitives(self) -> None:
        runtime_files = [
            "frontend-modern/src/components/Settings/APIAccessPanel.tsx",
            "frontend-modern/src/components/Settings/AIModelSelectionSection.tsx",
            "frontend-modern/src/components/Settings/AIRuntimeControlsSection.tsx",
            "frontend-modern/src/components/Settings/AISettings.tsx",
            "frontend-modern/src/components/Settings/AISettingsStatusAndActions.tsx",
            "frontend-modern/src/components/Settings/AuditLogPanel.tsx",
            "frontend-modern/src/components/Settings/AuditWebhookPanel.tsx",
            "frontend-modern/src/components/Settings/GeneralSettingsPanel.tsx",
            "frontend-modern/src/components/Settings/SecurityOverviewPanel.tsx",
            "frontend-modern/src/components/Settings/SSOProvidersPanel.tsx",
            "frontend-modern/src/components/Settings/UpdatesSettingsPanel.tsx",
            "frontend-modern/src/components/Settings/settingsNavigationModel.ts",
            "frontend-modern/src/components/Settings/settingsPanelRegistryContext.tsx",
            "frontend-modern/src/components/Settings/settingsPanelRegistryLoaders.ts",
            "frontend-modern/src/components/Settings/settingsNavCatalog.ts",
            "frontend-modern/src/components/Settings/settingsNavVisibility.ts",
            "frontend-modern/src/components/Settings/settingsTabSaveBehavior.ts",
            "frontend-modern/src/components/Settings/useSettingsNavigation.ts",
            "frontend-modern/src/components/Settings/useDiscoverySettingsState.ts",
            "frontend-modern/src/components/Settings/useSettingsInfrastructurePanelProps.ts",
            "frontend-modern/src/components/Settings/useSettingsPanelRegistry.tsx",
            "frontend-modern/src/components/Settings/useSettingsSystemPanels.tsx",
        ]
        result = lookup_paths(runtime_files)
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"frontend-primitives", "security-privacy"},
        )
        for file_entry in result["files"]:
            self.assertEqual(file_entry["classification"], "runtime")
            subsystems = {match["subsystem"] for match in file_entry["matches"]}
            if file_entry["path"] in {
                "frontend-modern/src/components/Settings/APIAccessPanel.tsx",
                "frontend-modern/src/components/Settings/GeneralSettingsPanel.tsx",
                "frontend-modern/src/components/Settings/SecurityOverviewPanel.tsx",
            }:
                self.assertEqual(subsystems, {"frontend-primitives", "security-privacy"})
            else:
                self.assertEqual(subsystems, {"frontend-primitives"})
            match = next(
                match for match in file_entry["matches"] if match["subsystem"] == "frontend-primitives"
            )
            self.assertEqual(match["contract"], "docs/release-control/v6/internal/subsystems/frontend-primitives.md")
            self.assertEqual(match["lane_context"]["lane_id"], "L8")
            if file_entry["path"] == "frontend-modern/src/components/Settings/UpdatesSettingsPanel.tsx":
                self.assertEqual(match["verification_requirement"]["id"], "settings-update-feedback")
                self.assertEqual(match["verification_requirement"]["exact_files"], [
                    "frontend-modern/src/utils/__tests__/updatesPresentation.test.ts"
                ])
                continue
            self.assertEqual(
                match["verification_requirement"]["id"],
                "settings-shell-and-framing",
            )
            self.assertEqual(
                match["verification_requirement"]["exact_files"],
                [
                    "frontend-modern/src/components/Settings/__tests__/AISettings.test.tsx",
                    "frontend-modern/src/components/Settings/__tests__/dataHandlingPanelModel.test.ts",
                    "frontend-modern/src/components/Settings/__tests__/patrolReadinessBanner.issue1640.test.ts",
                    "frontend-modern/src/components/Settings/__tests__/settingsArchitecture.test.ts",
                    "frontend-modern/src/components/Settings/__tests__/useAuditLogPanelState.test.tsx",
                    "frontend-modern/src/components/Settings/__tests__/useSettingsNavigation.test.tsx",
                ],
            )

    def test_lookup_paths_assigns_organization_sharing_panel_to_organization_settings(self) -> None:
        result = lookup_paths(["frontend-modern/src/components/Settings/OrganizationSharingPanel.tsx"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"organization-settings"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"organization-settings"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/organization-settings.md",
        )
        self.assertEqual(match["lane_context"]["lane_id"], "L14")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "organization-settings-surface",
        )
        self.assertEqual(
            match["verification_requirement"]["exact_files"],
            [
                "frontend-modern/src/api/__tests__/orgs.test.ts",
                "frontend-modern/src/components/Settings/__tests__/OrganizationAccessPanel.test.tsx",
                "frontend-modern/src/components/Settings/__tests__/OrganizationOverviewPanel.test.tsx",
                "frontend-modern/src/components/Settings/__tests__/OrganizationSharingPanel.test.tsx",
                "frontend-modern/src/components/Settings/__tests__/RBACPaywallPanels.test.tsx",
                "frontend-modern/src/components/shared/SharedPrimitives.guardrails.test.ts",
                "frontend-modern/src/utils/__tests__/orgUtils.test.ts",
                "frontend-modern/src/utils/__tests__/organizationRolePresentation.test.ts",
                "frontend-modern/src/utils/__tests__/organizationSettingsPresentation.test.ts",
                "frontend-modern/src/utils/__tests__/rbacPresentation.test.ts",
            ],
        )

    def test_lookup_paths_assigns_organization_sharing_state_to_organization_settings(self) -> None:
        result = lookup_paths(
            ["frontend-modern/src/components/Settings/useOrganizationSharingPanelState.ts"]
        )
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"organization-settings"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"organization-settings"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/organization-settings.md",
        )
        self.assertEqual(match["lane_context"]["lane_id"], "L14")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "organization-settings-surface",
        )

    def test_lookup_paths_assigns_organization_access_state_to_organization_settings(self) -> None:
        result = lookup_paths(
            ["frontend-modern/src/components/Settings/useOrganizationAccessPanelState.ts"]
        )
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"organization-settings"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"organization-settings"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/organization-settings.md",
        )
        self.assertEqual(match["lane_context"]["lane_id"], "L14")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "organization-settings-surface",
        )

    def test_lookup_paths_assigns_organization_access_members_section_to_organization_settings(
        self,
    ) -> None:
        result = lookup_paths(
            ["frontend-modern/src/components/Settings/OrganizationAccessMembersSection.tsx"]
        )
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"organization-settings"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"organization-settings"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/organization-settings.md",
        )
        self.assertEqual(match["lane_context"]["lane_id"], "L14")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "organization-settings-surface",
        )

    def test_lookup_paths_assigns_organization_overview_state_to_organization_settings(self) -> None:
        result = lookup_paths(
            ["frontend-modern/src/components/Settings/useOrganizationOverviewPanelState.ts"]
        )
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"organization-settings"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"organization-settings"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/organization-settings.md",
        )
        self.assertEqual(match["lane_context"]["lane_id"], "L14")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "organization-settings-surface",
        )

    def test_lookup_paths_assigns_organization_overview_members_section_to_organization_settings(
        self,
    ) -> None:
        result = lookup_paths(
            ["frontend-modern/src/components/Settings/OrganizationOverviewMembersSection.tsx"]
        )
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"organization-settings"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"organization-settings"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/organization-settings.md",
        )
        self.assertEqual(match["lane_context"]["lane_id"], "L14")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "organization-settings-surface",
        )

    def test_lookup_paths_assigns_organization_outgoing_shares_section_to_organization_settings(
        self,
    ) -> None:
        result = lookup_paths(
            ["frontend-modern/src/components/Settings/OrganizationOutgoingSharesSection.tsx"]
        )
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"organization-settings"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"organization-settings"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/organization-settings.md",
        )
        self.assertEqual(match["lane_context"]["lane_id"], "L14")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "organization-settings-surface",
        )

    def test_lookup_paths_assigns_roles_panel_to_organization_settings(self) -> None:
        result = lookup_paths(["frontend-modern/src/components/Settings/RolesPanel.tsx"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"organization-settings"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"organization-settings"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/organization-settings.md",
        )
        self.assertEqual(match["lane_context"]["lane_id"], "L14")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "organization-settings-surface",
        )
        self.assertEqual(
            match["verification_requirement"]["exact_files"],
            [
                "frontend-modern/src/api/__tests__/orgs.test.ts",
                "frontend-modern/src/components/Settings/__tests__/OrganizationAccessPanel.test.tsx",
                "frontend-modern/src/components/Settings/__tests__/OrganizationOverviewPanel.test.tsx",
                "frontend-modern/src/components/Settings/__tests__/OrganizationSharingPanel.test.tsx",
                "frontend-modern/src/components/Settings/__tests__/RBACPaywallPanels.test.tsx",
                "frontend-modern/src/components/shared/SharedPrimitives.guardrails.test.ts",
                "frontend-modern/src/utils/__tests__/orgUtils.test.ts",
                "frontend-modern/src/utils/__tests__/organizationRolePresentation.test.ts",
                "frontend-modern/src/utils/__tests__/organizationSettingsPresentation.test.ts",
                "frontend-modern/src/utils/__tests__/rbacPresentation.test.ts",
            ],
        )

    def test_lookup_paths_assigns_user_assignments_panel_to_organization_settings(self) -> None:
        result = lookup_paths(["frontend-modern/src/components/Settings/UserAssignmentsPanel.tsx"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"organization-settings"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"organization-settings"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/organization-settings.md",
        )
        self.assertEqual(match["lane_context"]["lane_id"], "L14")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "organization-settings-surface",
        )
        self.assertEqual(
            match["verification_requirement"]["exact_files"],
            [
                "frontend-modern/src/api/__tests__/orgs.test.ts",
                "frontend-modern/src/components/Settings/__tests__/OrganizationAccessPanel.test.tsx",
                "frontend-modern/src/components/Settings/__tests__/OrganizationOverviewPanel.test.tsx",
                "frontend-modern/src/components/Settings/__tests__/OrganizationSharingPanel.test.tsx",
                "frontend-modern/src/components/Settings/__tests__/RBACPaywallPanels.test.tsx",
                "frontend-modern/src/components/shared/SharedPrimitives.guardrails.test.ts",
                "frontend-modern/src/utils/__tests__/orgUtils.test.ts",
                "frontend-modern/src/utils/__tests__/organizationRolePresentation.test.ts",
                "frontend-modern/src/utils/__tests__/organizationSettingsPresentation.test.ts",
                "frontend-modern/src/utils/__tests__/rbacPresentation.test.ts",
            ],
        )

    def test_lookup_paths_assigns_roles_panel_state_to_organization_settings(self) -> None:
        result = lookup_paths(["frontend-modern/src/components/Settings/useRolesPanelState.ts"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"organization-settings"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"organization-settings"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/organization-settings.md",
        )
        self.assertEqual(match["lane_context"]["lane_id"], "L14")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "organization-settings-surface",
        )

    def test_lookup_paths_assigns_user_assignments_dialog_to_organization_settings(self) -> None:
        result = lookup_paths(["frontend-modern/src/components/Settings/UserAssignmentsDialog.tsx"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"organization-settings"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"organization-settings"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/organization-settings.md",
        )
        self.assertEqual(match["lane_context"]["lane_id"], "L14")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "organization-settings-surface",
        )

    def test_lookup_paths_assigns_organization_model_to_organization_settings(self) -> None:
        result = lookup_paths(["internal/models/organization.go"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"organization-settings"},
        )
        match = result["files"][0]["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/organization-settings.md",
        )
        self.assertEqual(match["lane_context"]["lane_id"], "L14")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "organization-domain-model",
        )
        self.assertEqual(
            match["verification_requirement"]["exact_files"],
            [
                "internal/api/org_handlers_test.go",
                "internal/api/org_lifecycle_handlers_test.go",
                "internal/api/org_validation_test.go",
                "internal/models/organization_additional_test.go",
            ],
        )

    def test_lookup_paths_assigns_orgs_api_to_shared_organization_settings_and_api_contracts(
        self,
    ) -> None:
        result = lookup_paths(["frontend-modern/src/api/orgs.ts"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"api-contracts", "organization-settings"},
        )

        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            file_entry["shared_ownership"]["subsystems"],
            ["api-contracts", "organization-settings"],
        )

        by_subsystem = {match["subsystem"]: match for match in file_entry["matches"]}
        self.assertEqual(set(by_subsystem), {"api-contracts", "organization-settings"})

        api_match = by_subsystem["api-contracts"]
        self.assertEqual(
            api_match["contract"],
            "docs/release-control/v6/internal/subsystems/api-contracts.md",
        )
        self.assertEqual(
            api_match["verification_requirement"]["id"],
            "frontend-api-clients",
        )
        self.assertEqual(
            api_match["verification_requirement"]["exact_files"],
            ["frontend-modern/src/types/api.ts"],
        )

        organization_match = by_subsystem["organization-settings"]
        self.assertEqual(
            organization_match["contract"],
            "docs/release-control/v6/internal/subsystems/organization-settings.md",
        )
        self.assertEqual(organization_match["lane_context"]["lane_id"], "L14")
        self.assertEqual(
            organization_match["verification_requirement"]["id"],
            "organization-api-clients",
        )
        self.assertEqual(
            organization_match["verification_requirement"]["exact_files"],
            [
                "frontend-modern/src/api/__tests__/orgs.test.ts",
                "frontend-modern/src/api/__tests__/rbac.test.ts",
            ],
        )
        self.assertEqual(
            organization_match["matched_contract_references"],
            [
                {
                    **_contract_reference(
                        "docs/release-control/v6/internal/subsystems/organization-settings.md",
                        "1. `frontend-modern/src/api/orgs.ts`",
                        "frontend-modern/src/api/orgs.ts",
                    ),
                    "heading": "## Canonical Files",
                },
                {
                    **_contract_reference(
                        "docs/release-control/v6/internal/subsystems/organization-settings.md",
                        "1. `frontend-modern/src/api/orgs.ts` shared with",
                        "frontend-modern/src/api/orgs.ts",
                    ),
                    "heading": "## Shared Boundaries",
                },
                {
                    **_contract_reference(
                        "docs/release-control/v6/internal/subsystems/organization-settings.md",
                        "3. Route organization and RBAC frontend transport changes through",
                        "frontend-modern/src/api/orgs.ts",
                    ),
                    "heading": "## Extension Points",
                },
            ],
        )

    def test_lookup_paths_assigns_rbac_backend_to_shared_organization_settings_and_api_contracts(
        self,
    ) -> None:
        result = lookup_paths(["internal/api/access_control_handlers.go"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"api-contracts", "organization-settings"},
        )

        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            file_entry["shared_ownership"]["subsystems"],
            ["api-contracts", "organization-settings"],
        )

        by_subsystem = {match["subsystem"]: match for match in file_entry["matches"]}
        self.assertEqual(set(by_subsystem), {"api-contracts", "organization-settings"})

        api_match = by_subsystem["api-contracts"]
        self.assertEqual(
            api_match["verification_requirement"]["id"],
            "backend-payload-contracts",
        )
        self.assertEqual(
            api_match["matched_contract_references"],
            [
                _contract_reference(
                    "docs/release-control/v6/internal/subsystems/api-contracts.md",
                    "62. `internal/api/access_control_handlers.go` shared with `organization-settings`",
                    "internal/api/access_control_handlers.go",
                ),
            ],
        )

        organization_match = by_subsystem["organization-settings"]
        self.assertEqual(
            organization_match["verification_requirement"]["id"],
            "organization-rbac-transport",
        )
        self.assertEqual(
            organization_match["verification_requirement"]["exact_files"],
            [
                "internal/api/enterprise_extension_rbac_admin_test.go",
                "internal/api/rbac_admin_handlers_test.go",
                "internal/api/rbac_handlers_additional_test.go",
                "internal/api/rbac_handlers_more_test.go",
                "internal/api/rbac_handlers_test.go",
            ],
        )
        self.assertEqual(
            organization_match["matched_contract_references"],
            [
                {
                    **_contract_reference(
                        "docs/release-control/v6/internal/subsystems/organization-settings.md",
                        "34. `internal/api/access_control_handlers.go`",
                        "internal/api/access_control_handlers.go",
                    ),
                    "heading": "## Canonical Files",
                },
                {
                    **_contract_reference(
                        "docs/release-control/v6/internal/subsystems/organization-settings.md",
                        "3. `internal/api/access_control_handlers.go` shared with",
                        "internal/api/access_control_handlers.go",
                    ),
                    "heading": "## Shared Boundaries",
                },
                {
                    **_contract_reference(
                        "docs/release-control/v6/internal/subsystems/organization-settings.md",
                        "5. Keep RBAC role, assignment, and admin recovery transport aligned through",
                        "internal/api/access_control_handlers.go",
                    ),
                    "heading": "## Extension Points",
                },
            ],
        )

    def test_lookup_paths_assigns_ai_intelligence_page_to_patrol_intelligence(self) -> None:
        result = lookup_paths(["frontend-modern/src/pages/AIIntelligence.tsx"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"patrol-intelligence"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"patrol-intelligence"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/patrol-intelligence.md",
        )
        self.assertEqual(match["lane_context"]["lane_id"], "L6")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "patrol-page-and-state",
        )
        self.assertEqual(
            match["verification_requirement"]["exact_files"],
            PATROL_PAGE_AND_STATE_EXACT_FILES,
        )

    def test_lookup_paths_assigns_patrol_surface_to_patrol_intelligence(self) -> None:
        result = lookup_paths(["frontend-modern/src/features/patrol/PatrolIntelligenceSurface.tsx"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"patrol-intelligence"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"patrol-intelligence"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/patrol-intelligence.md",
        )
        self.assertEqual(match["lane_context"]["lane_id"], "L6")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "patrol-page-and-state",
        )
        self.assertEqual(
            match["verification_requirement"]["exact_files"],
            PATROL_PAGE_AND_STATE_EXACT_FILES,
        )

    def test_lookup_paths_assigns_patrol_control_presentation_to_patrol_intelligence(
        self,
    ) -> None:
        result = lookup_paths(["frontend-modern/src/features/patrol/patrolControlPresentation.ts"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"patrol-intelligence"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"patrol-intelligence"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/patrol-intelligence.md",
        )
        self.assertEqual(match["lane_context"]["lane_id"], "L6")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "patrol-page-and-state",
        )
        self.assertEqual(
            match["verification_requirement"]["exact_files"],
            PATROL_PAGE_AND_STATE_EXACT_FILES,
        )

    def test_lookup_paths_assigns_patrol_state_hook_to_patrol_intelligence(self) -> None:
        result = lookup_paths(["frontend-modern/src/features/patrol/usePatrolIntelligenceState.ts"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"patrol-intelligence"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"patrol-intelligence"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/patrol-intelligence.md",
        )
        self.assertEqual(match["lane_context"]["lane_id"], "L6")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "patrol-page-and-state",
        )
        self.assertEqual(
            match["verification_requirement"]["exact_files"],
            PATROL_PAGE_AND_STATE_EXACT_FILES,
        )

    def test_lookup_paths_assigns_patrol_investigation_context_model_to_patrol_intelligence(
        self,
    ) -> None:
        result = lookup_paths(
            ["frontend-modern/src/features/patrol/patrolInvestigationContextModel.ts"]
        )
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"patrol-intelligence"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"patrol-intelligence"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(
            match["verification_requirement"]["id"],
            "patrol-page-and-state",
        )

    def test_lookup_paths_assigns_ai_intelligence_summary_model_to_patrol_intelligence(
        self,
    ) -> None:
        result = lookup_paths(
            ["frontend-modern/src/stores/aiIntelligenceSummaryModel.ts"]
        )
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"patrol-intelligence"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"patrol-intelligence"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/patrol-intelligence.md",
        )
        self.assertEqual(match["lane_context"]["lane_id"], "L6")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "patrol-page-and-state",
        )

    def test_lookup_paths_assigns_findings_panel_to_patrol_intelligence(self) -> None:
        result = lookup_paths(["frontend-modern/src/components/AI/FindingsPanel.tsx"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"patrol-intelligence"},
        )
        match = result["files"][0]["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/patrol-intelligence.md",
        )
        self.assertEqual(match["lane_context"]["lane_id"], "L6")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "patrol-findings-and-approvals",
        )
        self.assertEqual(
            match["verification_requirement"]["exact_files"],
            [
                "frontend-modern/src/components/AI/__tests__/FindingsPanel.links.test.tsx",
                "frontend-modern/src/components/AI/__tests__/FindingsPanel.test.ts",
                "frontend-modern/src/components/patrol/__tests__/ApprovalSection.test.tsx",
                "frontend-modern/src/components/patrol/__tests__/InvestigationSection.test.tsx",
                "frontend-modern/src/utils/__tests__/approvalRiskPresentation.test.ts",
                "frontend-modern/src/utils/__tests__/approvalState.test.ts",
                "frontend-modern/src/utils/__tests__/findingAlertIdentity.test.ts",
                "frontend-modern/src/utils/__tests__/remediationPresentation.test.ts",
            ],
        )

    def test_lookup_paths_assigns_remediation_presentation_to_patrol_intelligence(self) -> None:
        result = lookup_paths(["frontend-modern/src/utils/remediationPresentation.ts"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"patrol-intelligence"},
        )
        match = result["files"][0]["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/patrol-intelligence.md",
        )
        self.assertEqual(match["lane_context"]["lane_id"], "L6")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "patrol-findings-and-approvals",
        )
        self.assertEqual(
            match["verification_requirement"]["exact_files"],
            [
                "frontend-modern/src/components/AI/__tests__/FindingsPanel.links.test.tsx",
                "frontend-modern/src/components/AI/__tests__/FindingsPanel.test.ts",
                "frontend-modern/src/components/patrol/__tests__/ApprovalSection.test.tsx",
                "frontend-modern/src/components/patrol/__tests__/InvestigationSection.test.tsx",
                "frontend-modern/src/utils/__tests__/approvalRiskPresentation.test.ts",
                "frontend-modern/src/utils/__tests__/approvalState.test.ts",
                "frontend-modern/src/utils/__tests__/findingAlertIdentity.test.ts",
                "frontend-modern/src/utils/__tests__/remediationPresentation.test.ts",
            ],
        )

    def test_lookup_paths_assigns_infrastructure_install_state_to_shared_agent_lifecycle_and_api_contracts(
        self,
    ) -> None:
        result = lookup_paths(
            ["frontend-modern/src/components/Settings/useInfrastructureInstallState.tsx"]
        )
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"agent-lifecycle", "api-contracts"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            file_entry["shared_ownership"]["subsystems"],
            ["agent-lifecycle", "api-contracts"],
        )
        matches = {match["subsystem"] for match in file_entry["matches"]}
        self.assertEqual(matches, {"agent-lifecycle", "api-contracts"})

        by_subsystem = {match["subsystem"]: match for match in file_entry["matches"]}
        api_match = by_subsystem["api-contracts"]
        lifecycle_match = by_subsystem["agent-lifecycle"]

        self.assertEqual(
            api_match["verification_requirement"]["id"],
            "unified-agent-settings-surface",
        )
        self.assertEqual(
            api_match["verification_requirement"]["exact_files"],
            [
                "frontend-modern/src/api/__tests__/agentProfiles.test.ts",
                "frontend-modern/src/api/__tests__/monitoring.test.ts",
                "frontend-modern/src/api/__tests__/security.test.ts",
                "frontend-modern/src/components/Settings/__tests__/InfrastructureOperationsModel.test.tsx",
            ],
        )
        self.assertEqual(
            lifecycle_match["verification_requirement"]["id"],
            "unified-agent-settings-surface",
        )
        self.assertEqual(
            lifecycle_match["verification_requirement"]["exact_files"],
            [
                "frontend-modern/src/api/__tests__/agentProfiles.test.ts",
                "frontend-modern/src/api/__tests__/monitoring.test.ts",
                "frontend-modern/src/components/Settings/__tests__/InfrastructureOperationsModel.test.tsx",
                "frontend-modern/src/components/Settings/__tests__/settingsArchitecture.test.ts",
                "tests/integration/tests/83-product-trust-accessibility.spec.ts",
            ],
        )

    def test_lookup_paths_assigns_infrastructure_configured_nodes_state_to_shared_agent_lifecycle_and_api_contracts(
        self,
    ) -> None:
        result = lookup_paths(
            ["frontend-modern/src/components/Settings/useInfrastructureConfiguredNodesState.ts"]
        )
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"agent-lifecycle", "api-contracts"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            file_entry["shared_ownership"]["subsystems"],
            ["agent-lifecycle", "api-contracts"],
        )
        matches = {match["subsystem"] for match in file_entry["matches"]}
        self.assertEqual(matches, {"agent-lifecycle", "api-contracts"})

        by_subsystem = {match["subsystem"]: match for match in file_entry["matches"]}
        api_match = by_subsystem["api-contracts"]
        lifecycle_match = by_subsystem["agent-lifecycle"]

        self.assertEqual(
            api_match["verification_requirement"]["id"],
            "unified-agent-settings-surface",
        )
        self.assertEqual(
            lifecycle_match["verification_requirement"]["id"],
            "platform-connections-workspace-surface",
        )

    def test_lookup_paths_assigns_infrastructure_discovery_runtime_state_to_shared_agent_lifecycle_and_api_contracts(
        self,
    ) -> None:
        result = lookup_paths(
            ["frontend-modern/src/components/Settings/useInfrastructureDiscoveryRuntimeState.ts"]
        )
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"agent-lifecycle", "api-contracts"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            file_entry["shared_ownership"]["subsystems"],
            ["agent-lifecycle", "api-contracts"],
        )
        matches = {match["subsystem"] for match in file_entry["matches"]}
        self.assertEqual(matches, {"agent-lifecycle", "api-contracts"})

        by_subsystem = {match["subsystem"]: match for match in file_entry["matches"]}
        api_match = by_subsystem["api-contracts"]
        lifecycle_match = by_subsystem["agent-lifecycle"]

        self.assertEqual(
            api_match["verification_requirement"]["id"],
            "unified-agent-settings-surface",
        )
        self.assertEqual(
            lifecycle_match["verification_requirement"]["id"],
            "platform-connections-workspace-surface",
        )

    def test_lookup_paths_assigns_infrastructure_installer_section_to_agent_lifecycle(self) -> None:
        result = lookup_paths(
            ["frontend-modern/src/components/Settings/InfrastructureInstallerSection.tsx"]
        )
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"agent-lifecycle"},
        )

        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertIsNone(file_entry["shared_ownership"])
        self.assertEqual(len(file_entry["matches"]), 1)

        match = file_entry["matches"][0]
        self.assertEqual(match["subsystem"], "agent-lifecycle")
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/agent-lifecycle.md",
        )
        self.assertEqual(match["lane_context"]["lane_id"], "L16")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "unified-agent-settings-surface",
        )
        self.assertEqual(
            match["verification_requirement"]["exact_files"],
            [
                "frontend-modern/src/api/__tests__/agentProfiles.test.ts",
                "frontend-modern/src/api/__tests__/monitoring.test.ts",
                "frontend-modern/src/components/Settings/__tests__/InfrastructureOperationsModel.test.tsx",
                "frontend-modern/src/components/Settings/__tests__/settingsArchitecture.test.ts",
                "tests/integration/tests/83-product-trust-accessibility.spec.ts",
            ],
        )

    def test_lookup_paths_assigns_separate_action_runner_to_agent_lifecycle(self) -> None:
        result = lookup_paths(
            [
                "cmd/pulse-agent-runner/main.go",
                "internal/actionrunner/runner.go",
                "internal/dockeragent/action_runtime.go",
            ]
        )
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"agent-lifecycle"},
        )
        for file_entry in result["files"]:
            self.assertEqual(file_entry["classification"], "runtime")
            self.assertEqual(len(file_entry["matches"]), 1)
            match = file_entry["matches"][0]
            self.assertEqual(match["subsystem"], "agent-lifecycle")
            self.assertEqual(
                match["verification_requirement"]["id"],
                "action-runner-runtime",
            )
            self.assertEqual(
                match["verification_requirement"]["exact_files"],
                [
                    "cmd/pulse-agent-runner/main_test.go",
                    "internal/agentexec/server_websocket_test.go",
                    "internal/hostagent/action_runner_client_test.go",
                ],
            )

    def test_lookup_paths_reports_windows_installer_as_shared_boundary(self) -> None:
        result = lookup_paths(["scripts/install.ps1"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"agent-lifecycle", "deployment-installability"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            file_entry["shared_ownership"]["subsystems"],
            ["agent-lifecycle", "deployment-installability"],
        )
        matches = {match["subsystem"] for match in file_entry["matches"]}
        self.assertEqual(matches, {"agent-lifecycle", "deployment-installability"})

        by_subsystem = {match["subsystem"]: match for match in file_entry["matches"]}
        lifecycle_match = by_subsystem["agent-lifecycle"]
        installability_match = by_subsystem["deployment-installability"]

        self.assertEqual(
            lifecycle_match["contract"],
            "docs/release-control/v6/internal/subsystems/agent-lifecycle.md",
        )
        self.assertEqual(lifecycle_match["lane_context"]["lane_id"], "L16")
        self.assertEqual(
            lifecycle_match["verification_requirement"]["id"],
            "windows-agent-installer-runtime",
        )
        self.assertEqual(
            lifecycle_match["verification_requirement"]["exact_files"],
            [
                "scripts/installtests/install_ps1_test.go",
            ],
        )

        self.assertEqual(
            installability_match["contract"],
            "docs/release-control/v6/internal/subsystems/deployment-installability.md",
        )
        self.assertEqual(installability_match["lane_context"]["lane_id"], "L1")
        self.assertEqual(
            installability_match["verification_requirement"]["id"],
            "deployment-script-runtime",
        )
        self.assertEqual(
            installability_match["verification_requirement"]["exact_files"],
            [
                "scripts/installtests/install_docker_sh_test.go",
                "scripts/installtests/install_ps1_test.go",
                "scripts/installtests/install_sh_test.go",
                "scripts/installtests/pulse_auto_update_test.go",
                "scripts/installtests/root_install_sh_test.go",
            ],
        )

    def test_lookup_paths_assigns_mcp_installers_to_deployment_installability(self) -> None:
        result = lookup_paths(["scripts/install-mcp.sh", "scripts/install-mcp.ps1"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"deployment-installability"},
        )
        for file_entry in result["files"]:
            self.assertEqual(file_entry["classification"], "runtime")
            self.assertEqual(
                {match["subsystem"] for match in file_entry["matches"]},
                {"deployment-installability"},
            )
            match = file_entry["matches"][0]
            self.assertEqual(
                match["contract"],
                "docs/release-control/v6/internal/subsystems/deployment-installability.md",
            )
            self.assertEqual(match["lane_context"]["lane_id"], "L1")
            self.assertEqual(
                match["verification_requirement"]["id"],
                "pulse-mcp-installer-release-runtime",
            )
            self.assertEqual(
                match["verification_requirement"]["exact_files"],
                ["scripts/installtests/build_release_assets_test.go"],
            )

    def test_lookup_paths_assigns_container_installer_to_deployment_installability(self) -> None:
        result = lookup_paths(["scripts/install-container-agent.sh"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"deployment-installability"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"deployment-installability"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/deployment-installability.md",
        )
        self.assertEqual(match["lane_context"]["lane_id"], "L1")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "deployment-script-runtime",
        )
        self.assertEqual(
            match["verification_requirement"]["exact_files"],
            [
                "scripts/installtests/install_docker_sh_test.go",
                "scripts/installtests/install_ps1_test.go",
                "scripts/installtests/install_sh_test.go",
                "scripts/installtests/pulse_auto_update_test.go",
                "scripts/installtests/root_install_sh_test.go",
            ],
        )

    def test_lookup_paths_assigns_auto_update_script_to_deployment_installability(self) -> None:
        result = lookup_paths(["scripts/pulse-auto-update.sh"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"deployment-installability"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"deployment-installability"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/deployment-installability.md",
        )
        self.assertEqual(match["lane_context"]["lane_id"], "L1")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "unattended-update-runtime",
        )
        self.assertEqual(
            match["verification_requirement"]["exact_files"],
            [
                "scripts/installtests/pulse_auto_update_consent_test.go",
                "scripts/installtests/pulse_auto_update_test.go",
            ],
        )

    def test_lookup_paths_assigns_sensor_proxy_uninstall_to_trust_proof(self) -> None:
        result = lookup_paths(["scripts/uninstall-sensor-proxy.sh"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"deployment-installability"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        match = file_entry["matches"][0]
        self.assertEqual(match["lane_context"]["lane_id"], "L1")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "legacy-sensor-proxy-cleanup",
        )
        self.assertEqual(
            match["verification_requirement"]["exact_files"],
            [
                "scripts/installtests/uninstall_sensor_proxy_test.go",
                "scripts/release_control/ssh_host_key_policy_test.py",
            ],
        )

    def test_lookup_paths_assigns_control_plane_rollout_command_to_deployment_installability(self) -> None:
        result = lookup_paths(["cmd/pulse-control-plane/main.go"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"deployment-installability"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"deployment-installability"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/deployment-installability.md",
        )
        self.assertEqual(match["lane_context"]["lane_id"], "L1")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "hosted-runtime-rollout-control",
        )
        self.assertEqual(
            match["verification_requirement"]["exact_files"],
            [
                "cmd/pulse-control-plane/provider_msp_backup_test.go",
                "cmd/pulse-control-plane/provider_msp_install_proof_test.go",
                "cmd/pulse-control-plane/provider_msp_preflight_test.go",
                "cmd/pulse-control-plane/provider_msp_proof_test.go",
                "cmd/pulse-control-plane/provider_msp_recover_test.go",
                "cmd/pulse-control-plane/provider_msp_status_test.go",
                "internal/cloudcp/docker/manager_test.go",
                "internal/cloudcp/provider_msp_backup_test.go",
                "internal/cloudcp/provider_msp_recovery_test.go",
                "internal/cloudcp/tenant_runtime_rollout_test.go",
                "scripts/installtests/provider_msp_deploy_test.go",
            ],
        )

    def test_lookup_paths_assigns_release_notes_index_to_deployment_installability(self) -> None:
        result = lookup_paths(["docs/RELEASE_NOTES.md"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"deployment-installability"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"deployment-installability"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/deployment-installability.md",
        )
        self.assertEqual(match["lane_context"]["lane_id"], "L1")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "release-promotion-metadata-runtime",
        )
        self.assertEqual(
            match["verification_requirement"]["exact_files"],
            RELEASE_PROMOTION_METADATA_EXACT_FILES,
        )

    def test_lookup_paths_assigns_rc_release_packet_docs_to_deployment_installability(self) -> None:
        result = lookup_paths(["docs/releases/V6_CHANGELOG_RC2_DRAFT.md"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"deployment-installability"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"deployment-installability"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/deployment-installability.md",
        )
        self.assertEqual(match["lane_context"]["lane_id"], "L1")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "release-promotion-metadata-runtime",
        )
        self.assertEqual(
            match["verification_requirement"]["exact_files"],
            RELEASE_PROMOTION_METADATA_EXACT_FILES,
        )

    def test_lookup_paths_assigns_stable_and_historical_release_packet_docs_to_deployment_installability(self) -> None:
        result = lookup_paths(
            [
                "docs/releases/RELEASE_NOTES_v6.md",
                "docs/releases/RELEASE_NOTES_v6_RC1.md",
                "docs/releases/V6_CHANGELOG.md",
                "docs/releases/V6_CHANGELOG_RC1.md",
            ]
        )
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"deployment-installability"},
        )
        for file_entry in result["files"]:
            self.assertEqual(file_entry["classification"], "runtime")
            self.assertEqual(
                {match["subsystem"] for match in file_entry["matches"]},
                {"deployment-installability"},
            )
            match = file_entry["matches"][0]
            self.assertEqual(
                match["contract"],
                "docs/release-control/v6/internal/subsystems/deployment-installability.md",
            )
            self.assertEqual(match["lane_context"]["lane_id"], "L1")
            self.assertEqual(
                match["verification_requirement"]["id"],
                "release-promotion-metadata-runtime",
            )
            self.assertEqual(
                match["verification_requirement"]["exact_files"],
                RELEASE_PROMOTION_METADATA_EXACT_FILES,
            )

    def test_lookup_paths_assigns_upgrade_guide_to_deployment_installability(self) -> None:
        result = lookup_paths(["docs/UPGRADE_v6.md"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"deployment-installability"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"deployment-installability"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/deployment-installability.md",
        )
        self.assertEqual(match["lane_context"]["lane_id"], "L1")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "release-promotion-metadata-runtime",
        )
        self.assertEqual(
            match["verification_requirement"]["exact_files"],
            RELEASE_PROMOTION_METADATA_EXACT_FILES,
        )

    def test_lookup_paths_assigns_v6_feedback_template_to_deployment_installability(self) -> None:
        result = lookup_paths([".github/ISSUE_TEMPLATE/v6_rc_feedback.yml"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"deployment-installability"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"deployment-installability"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/deployment-installability.md",
        )
        self.assertEqual(match["lane_context"]["lane_id"], "L1")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "release-promotion-metadata-runtime",
        )
        self.assertEqual(
            match["verification_requirement"]["exact_files"],
            RELEASE_PROMOTION_METADATA_EXACT_FILES,
        )

    def test_lookup_paths_assigns_version_file_to_deployment_installability(self) -> None:
        result = lookup_paths(["VERSION"])
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"deployment-installability"},
        )
        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            {match["subsystem"] for match in file_entry["matches"]},
            {"deployment-installability"},
        )
        match = file_entry["matches"][0]
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/deployment-installability.md",
        )
        self.assertEqual(match["lane_context"]["lane_id"], "L1")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "release-promotion-metadata-runtime",
        )
        self.assertEqual(
            match["verification_requirement"]["exact_files"],
            RELEASE_PROMOTION_METADATA_EXACT_FILES,
        )

    def test_lookup_paths_assigns_helm_chart_to_deployment_installability(self) -> None:
        result = lookup_paths(
            [
                "deploy/helm/pulse/Chart.yaml",
                "deploy/helm/pulse/README.md",
                "deploy/helm/pulse/templates/deployment.yaml",
                "deploy/helm/pulse/values.yaml",
            ]
        )
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"deployment-installability"},
        )
        for file_entry in result["files"]:
            self.assertEqual(file_entry["classification"], "runtime")
            self.assertEqual(
                {match["subsystem"] for match in file_entry["matches"]},
                {"deployment-installability"},
            )
            match = file_entry["matches"][0]
            self.assertEqual(
                match["contract"],
                "docs/release-control/v6/internal/subsystems/deployment-installability.md",
            )
            self.assertEqual(match["lane_context"]["lane_id"], "L1")
            self.assertEqual(
                match["verification_requirement"]["id"],
                "helm-chart-release-runtime",
            )
            self.assertEqual(
                match["verification_requirement"]["exact_files"],
                [
                    "scripts/installtests/build_release_assets_test.go",
                    "scripts/release_control/subsystem_lookup_test.py",
                ],
            )

    def test_lookup_paths_assigns_secure_storage_hardening_to_security_privacy(self) -> None:
        result = lookup_paths(
            [
                "internal/cloudcp/auth/magiclink.go",
                "internal/cloudcp/auth/magiclink_store.go",
                "internal/crypto/crypto.go",
                "internal/securityutil/secure_storage_dir.go",
            ]
        )
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"cloud-paid", "security-privacy"},
        )
        expected_subsystems_by_path = {
            "internal/cloudcp/auth/magiclink.go": {"cloud-paid", "security-privacy"},
            "internal/cloudcp/auth/magiclink_store.go": {"cloud-paid", "security-privacy"},
            "internal/crypto/crypto.go": {"security-privacy"},
            "internal/securityutil/secure_storage_dir.go": {"security-privacy"},
        }
        for file_entry in result["files"]:
            self.assertEqual(file_entry["classification"], "runtime")
            self.assertEqual(
                {match["subsystem"] for match in file_entry["matches"]},
                expected_subsystems_by_path[file_entry["path"]],
            )
            match = next(
                match
                for match in file_entry["matches"]
                if match["subsystem"] == "security-privacy"
            )
            self.assertEqual(
                match["contract"],
                "docs/release-control/v6/internal/subsystems/security-privacy.md",
            )
            self.assertEqual(match["lane_context"]["lane_id"], "L14")
            self.assertEqual(
                match["verification_requirement"]["id"],
                "storage-directory-security",
            )
            self.assertEqual(
                match["verification_requirement"]["exact_files"],
                [
                    "internal/cloudcp/auth/magiclink_test.go",
                    "internal/crypto/crypto_test.go",
                    "internal/securityutil/secure_storage_dir_test.go",
                ],
            )

    def test_lookup_paths_assigns_mock_runtime_fixture_authority_to_monitoring(self) -> None:
        result = lookup_paths(
            [
                "internal/mock/action_fixtures.go",
                "internal/mock/demo_scenarios.go",
                "internal/mock/fixture_graph.go",
                "internal/mock/platform_fixtures.go",
            ]
        )
        self.assertEqual(result["unowned_runtime_files"], [])
        self.assertEqual(
            {item["subsystem"] for item in result["impacted_subsystems"]},
            {"monitoring", "performance-and-scalability"},
        )
        for file_entry in result["files"]:
            self.assertEqual(file_entry["classification"], "runtime")
            expected_subsystems = {"monitoring"}
            if file_entry["path"] == "internal/mock/fixture_graph.go":
                expected_subsystems.add("performance-and-scalability")
            self.assertEqual(
                {match["subsystem"] for match in file_entry["matches"]},
                expected_subsystems,
            )
            match = next(
                match for match in file_entry["matches"] if match["subsystem"] == "monitoring"
            )
            self.assertEqual(
                match["contract"],
                "docs/release-control/v6/internal/subsystems/monitoring.md",
            )
            self.assertEqual(match["lane_context"]["lane_id"], "L13")
            self.assertEqual(
                match["verification_requirement"]["id"],
                "mock-runtime-fixtures",
            )
            self.assertEqual(
                match["verification_requirement"]["exact_files"],
                [
                    "internal/mock/action_fixtures_test.go",
                    "internal/mock/alert_incidents_test.go",
                    "internal/mock/canonical_api_guardrails_test.go",
                    "internal/mock/demo_scenarios_test.go",
                    "internal/mock/generator_test.go",
                    "internal/mock/integration_coverage_test.go",
                    "internal/mock/platform_fixtures_test.go",
                    "internal/mock/recovery_points_test.go",
                    "tests/integration/tests/43-platform-mock-runtime.spec.ts",
                ],
            )
            if file_entry["path"] == "internal/mock/fixture_graph.go":
                performance_match = next(
                    match
                    for match in file_entry["matches"]
                    if match["subsystem"] == "performance-and-scalability"
                )
                self.assertEqual(performance_match["lane_context"]["lane_id"], "L10")
                self.assertEqual(
                    performance_match["verification_requirement"]["id"],
                    "large-estate-realtime-state",
                )

    def test_lookup_paths_normalizes_absolute_repo_paths(self) -> None:
        absolute = str(Path(REPO_ROOT, "internal/api/resources.go"))
        result = lookup_paths([absolute])
        self.assertEqual(result["files"][0]["path"], "internal/api/resources.go")

    def test_lookup_paths_classifies_governance_files_as_ignored(self) -> None:
        result = lookup_paths(["docs/release-control/v6/internal/status.json"])
        self.assertEqual(result["files"][0]["classification"], "ignored")
        self.assertEqual(result["files"][0]["matches"], [])

    def test_lookup_paths_includes_relevant_open_decisions_for_lane(self) -> None:
        result = lookup_paths(["pkg/licensing/features.go"])
        match = next(
            item
            for item in result["files"][0]["matches"]
            if item["subsystem"] == "cloud-paid"
        )
        lane_context = match["lane_context"]
        self.assertEqual(lane_context["lane_id"], "L3")
        self.assertEqual({decision["id"] for decision in lane_context["open_decisions"]}, set())
        self.assertEqual(
            {gate["id"] for gate in lane_context["release_gates"]},
            {
                "cloud-hosted-tier-runtime-readiness",
                "commercial-cancellation-reactivation",
                "hosted-signup-billing-replay",
                "msp-provider-tenant-management",
                "paid-feature-entitlement-gating",
                "paid-runtime-build-attribution-alerting",
                "self-hosted-commercial-transition-exposure-safety",
                "upgrade-state-and-entitlement-preservation",
            },
        )

    def test_lookup_paths_keeps_pricing_and_migration_resolved_decisions_for_cloud_paid_lane(self) -> None:
        result = lookup_paths(["pkg/licensing/features.go"])
        match = next(
            item
            for item in result["files"][0]["matches"]
            if item["subsystem"] == "cloud-paid"
        )
        lane_context = match["lane_context"]
        self.assertEqual(lane_context["lane_id"], "L3")
        self.assertEqual(
            {decision["id"] for decision in lane_context["resolved_decisions"]},
            {
                "cloud-msp-availability-contract",
                "cloud-msp-price-id-propagation",
                "cloud-msp-stripe-prices",
                "hosted-tenant-runtime-hibernation",
                "legacy-grandfathering-eligibility-cutoff",
                "msp-buying-motion-lock",
                "msp-design-partner-growth-offer",
                "msp-provider-hosted-first-launch",
                "msp-provider-tier-limit-lock",
                "pre-ga-public-checkout-posture",
                "relay-commercial-invalidation-contract",
                "self-hosted-plans-surface-entitlement-first",
                "self-hosted-paid-surface-classification",
                "self-hosted-core-monitoring-free",
                "self-hosted-commercial-scope-support-contract",
                "self-hosted-commercial-surfaces-opt-in-posture",
                "self-hosted-business-tier-launch",
                "self-hosted-commercial-transition-contract",
                "self-hosted-paid-extras-packaging",
                "stable-release-promotion-model",
                "stripe-mapping-contract-lock",
                "trial-authority-saas-controlled",
                "unified-commercial-offer-projection-contract",
                "v5-pro-price-grandfathering",
            },
        )

    def test_lookup_paths_assigns_billing_admin_state_owner_to_cloud_paid(self) -> None:
        result = lookup_paths(
            ["frontend-modern/src/components/Settings/useBillingAdminPanelState.ts"]
        )
        self.assertEqual(result["unowned_runtime_files"], [])

        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(len(file_entry["matches"]), 1)

        match = file_entry["matches"][0]
        self.assertEqual(match["subsystem"], "cloud-paid")
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/cloud-paid.md",
        )
        self.assertEqual(match["lane_context"]["lane_id"], "L3")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "hosted-billing-admin-surface",
        )

    def test_lookup_paths_keeps_cross_cutting_resolved_decisions_for_lane(self) -> None:
        result = lookup_paths(["internal/monitoring/monitor.go"])
        match = next(
            item
            for item in result["files"][0]["matches"]
            if item["subsystem"] == "monitoring"
        )
        lane_context = match["lane_context"]
        self.assertEqual(lane_context["lane_id"], "L13")
        self.assertEqual(
            {decision["id"] for decision in lane_context["resolved_decisions"]},
            {
                "agent-ready-operations-api-cli-contract",
                "canonical-timeline-source-precedence",
                "host-type-migration-boundary-audit",
                "mixed-private-infrastructure-operations-direction",
                "platform-admission-first-lab-ready-stage",
                "platform-page-membership-overlap-v1",
                "platform-support-model-v1",
                "vmware-vsphere-vcenter-first-admission-model",
                "vmware-vsphere-vcenter-support-claim-ratchet",
            },
        )

    def test_lookup_paths_assigns_monitoring_discovery_runtime(self) -> None:
        result = lookup_paths(["internal/monitoring/poll_providers.go"])
        self.assertEqual(result["unowned_runtime_files"], [])

        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(len(file_entry["matches"]), 1)

        match = file_entry["matches"][0]
        self.assertEqual(match["subsystem"], "monitoring")
        self.assertEqual(match["contract"], "docs/release-control/v6/internal/subsystems/monitoring.md")
        self.assertEqual(match["lane_context"]["lane_id"], "L13")
        self.assertEqual(match["verification_requirement"]["id"], "discovery-provider-runtime")
        self.assertEqual(
            match["verification_requirement"]["exact_files"],
            [
                "internal/monitoring/kubernetes_agents_test.go",
                "internal/monitoring/monitor_host_agent_removal_lifecycle_test.go",
                "internal/monitoring/monitor_host_agents_test.go",
                "internal/monitoring/monitor_pbs_coverage_test.go",
                "internal/monitoring/monitor_pmg_test.go",
                "internal/monitoring/monitor_polling_test.go",
                "internal/monitoring/truenas_disk_history_scope_test.go",
                "internal/monitoring/truenas_poller_test.go",
                "internal/monitoring/vmware_poller_test.go",
            ],
        )

    def test_backup_history_response_has_explicit_ownership_and_proofs(self) -> None:
        runtime = "pkg/proxmox/backup_history_response.go"
        proofs = [
            "internal/monitoring/backup_task_inventory_lifecycle_test.go",
            "pkg/proxmox/backup_history_response_test.go",
        ]
        result = lookup_paths([runtime, *proofs])
        self.assertEqual(result["unowned_runtime_files"], [])
        match = result["files"][0]["matches"]
        self.assertEqual(len(match), 1)
        self.assertEqual(match[0]["subsystem"], "monitoring")
        self.assertEqual(match[0]["verification_requirement"]["id"], "backup-history-response")
        self.assertEqual(match[0]["verification_requirement"]["exact_files"], proofs)
        for entry in result["files"][1:]:
            self.assertTrue(any(
                item["subsystem"] == "monitoring" and
                item["verification_requirement"]["id"] == "backup-history-response"
                for item in entry["matches"]
            ))

    def test_lookup_paths_assigns_pbs_client_runtime_to_monitoring(self) -> None:
        result = lookup_paths([
            "pkg/pbs/client.go",
            "pkg/pbs/client_http_test.go",
            "pkg/pbs/backup_snapshot_identity_test.go",
        ])
        self.assertEqual(result["unowned_runtime_files"], [])

        for file_entry in result["files"]:
            self.assertEqual(len(file_entry["matches"]), 1)
            match = file_entry["matches"][0]
            self.assertEqual(match["subsystem"], "monitoring")
            self.assertEqual(
                match["contract"],
                "docs/release-control/v6/internal/subsystems/monitoring.md",
            )
            self.assertEqual(match["lane_context"]["lane_id"], "L13")
            self.assertEqual(
                match["verification_requirement"]["id"],
                "pbs-client-runtime",
            )
            self.assertEqual(
                match["verification_requirement"]["exact_files"],
                [
                    "pkg/pbs/auth_session_concurrency_test.go",
                    "pkg/pbs/backup_snapshot_identity_test.go",
                    "pkg/pbs/client_http_test.go",
                    "pkg/pbs/client_test.go",
                    "pkg/pbs/host_diagnostics_regression_test.go",
                    "pkg/pbs/namespace_status_test.go",
                ],
            )

    def test_lookup_paths_assigns_monitoring_metrics_history_runtime(self) -> None:
        result = lookup_paths(["internal/monitoring/metrics_history.go"])
        self.assertEqual(result["unowned_runtime_files"], [])

        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(len(file_entry["matches"]), 1)

        match = file_entry["matches"][0]
        self.assertEqual(match["subsystem"], "monitoring")
        self.assertEqual(match["contract"], "docs/release-control/v6/internal/subsystems/monitoring.md")
        self.assertEqual(match["lane_context"]["lane_id"], "L13")
        self.assertEqual(match["verification_requirement"]["id"], "metrics-history-runtime")
        self.assertEqual(
            match["verification_requirement"]["exact_files"],
            [
                "internal/monitoring/metric_window_provider_test.go",
                "internal/monitoring/metrics_history_concurrency_test.go",
                "internal/monitoring/metrics_history_memory_regression_test.go",
                "internal/monitoring/metrics_history_test.go",
                "internal/monitoring/metrics_test.go",
                "internal/monitoring/mock_metrics_history_test.go",
                "internal/monitoring/mock_metrics_seed_cache_test.go",
            ],
        )

    def test_lookup_paths_assigns_host_agent_ingest_runtime_to_shared_monitoring_and_agent_lifecycle(
        self,
    ) -> None:
        result = lookup_paths(["internal/monitoring/monitor_agents.go"])
        self.assertEqual(result["unowned_runtime_files"], [])

        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(
            file_entry["shared_ownership"]["subsystems"],
            ["agent-lifecycle", "monitoring"],
        )
        self.assertEqual(len(file_entry["matches"]), 2)

        by_subsystem = {match["subsystem"]: match for match in file_entry["matches"]}
        self.assertEqual(set(by_subsystem), {"agent-lifecycle", "monitoring"})

        lifecycle_match = by_subsystem["agent-lifecycle"]
        self.assertEqual(
            lifecycle_match["contract"],
            "docs/release-control/v6/internal/subsystems/agent-lifecycle.md",
        )
        self.assertEqual(lifecycle_match["lane_context"]["lane_id"], "L16")
        self.assertEqual(
            lifecycle_match["verification_requirement"]["id"],
            "host-agent-server-lifecycle",
        )
        self.assertEqual(
            lifecycle_match["verification_requirement"]["exact_files"],
            [
                "internal/api/agent_report_decode_io_stamp_compat_test.go",
                "internal/api/host_agent_removal_lifecycle_integration_test.go",
                "internal/config/host_continuity_test.go",
                "internal/models/metrics_types_test.go",
                "internal/monitoring/agent_report_counter_clock_test.go",
                "internal/monitoring/agent_report_io_counter_clock_test.go",
                "internal/monitoring/agent_report_libvirt_clock_test.go",
                "internal/monitoring/availability_probe_agent_test.go",
                "internal/monitoring/docker_filesystem_evidence_test.go",
                "internal/monitoring/docker_metric_presence_test.go",
                "internal/monitoring/monitor_host_agent_removal_lifecycle_test.go",
                "internal/monitoring/monitor_host_agents_test.go",
                "internal/monitoring/monitor_notification_startup_test.go",
                "internal/monitoring/monitor_snapshots_test.go",
                "internal/monitoring/physical_disk_roundtrip_test.go",
                "scripts/installtests/agent_state_dir_lifecycle_test.go",
                "scripts/installtests/install_ps1_test.go",
                "scripts/installtests/install_sh_test.go",
            ],
        )

        monitoring_match = by_subsystem["monitoring"]
        self.assertEqual(
            monitoring_match["contract"],
            "docs/release-control/v6/internal/subsystems/monitoring.md",
        )
        self.assertEqual(monitoring_match["lane_context"]["lane_id"], "L13")
        self.assertEqual(
            monitoring_match["verification_requirement"]["id"],
            "host-agent-ingest-runtime",
        )
        self.assertEqual(
            monitoring_match["verification_requirement"]["exact_files"],
            [
                "internal/config/host_continuity_test.go",
                "internal/monitoring/agent_report_counter_clock_test.go",
                "internal/monitoring/agent_report_io_counter_clock_test.go",
                "internal/monitoring/agent_report_libvirt_clock_test.go",
                "internal/monitoring/docker_filesystem_evidence_test.go",
                "internal/monitoring/docker_metric_presence_test.go",
                "internal/monitoring/issue1485_unraid_lifecycle_test.go",
                "internal/monitoring/issue1595_collection_trust_test.go",
                "internal/monitoring/monitor_docker_test.go",
                "internal/monitoring/monitor_host_agent_removal_lifecycle_test.go",
                "internal/monitoring/monitor_host_agents_test.go",
                "internal/monitoring/monitor_package_updates_test.go",
                "internal/unifiedresources/code_standards_test.go",
                "pkg/agents/host/report_io_counters_collected_at_test.go",
                "pkg/agents/host/report_test.go",
            ],
        )

    def test_lookup_paths_assigns_diskinventory_to_monitoring_collection_trust(self) -> None:
        result = lookup_paths(["pkg/diskinventory/identity.go"])
        self.assertEqual(result["unowned_runtime_files"], [])

        match = result["files"][0]["matches"][0]
        self.assertEqual(match["subsystem"], "monitoring")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "diskinventory-collection-trust",
        )
        self.assertEqual(
            match["verification_requirement"]["exact_files"],
            [
                "internal/hostagent/issue1595_sas_collection_test.go",
                "internal/monitoring/issue1595_collection_trust_test.go",
                "pkg/diskinventory/identity_test.go",
                "pkg/diskinventory/status_test.go",
            ],
        )

    def test_lookup_paths_assigns_docker_swarm_runtime_to_monitoring(self) -> None:
        result = lookup_paths(["internal/dockeragent/swarm.go"])
        self.assertEqual(result["unowned_runtime_files"], [])

        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(len(file_entry["matches"]), 1)

        match = file_entry["matches"][0]
        self.assertEqual(match["subsystem"], "monitoring")
        self.assertEqual(match["contract"], "docs/release-control/v6/internal/subsystems/monitoring.md")
        self.assertEqual(match["lane_context"]["lane_id"], "L13")
        self.assertEqual(match["verification_requirement"]["id"], "docker-swarm-runtime")
        self.assertEqual(
            match["verification_requirement"]["exact_files"],
            [
                "internal/dockeragent/swarm_test.go",
            ],
        )

    def test_lookup_paths_assigns_system_logs_runtime_owner_to_frontend_primitives(self) -> None:
        result = lookup_paths(
            ["frontend-modern/src/components/Settings/useSystemLogsPanelState.ts"]
        )
        self.assertEqual(result["unowned_runtime_files"], [])

        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(len(file_entry["matches"]), 1)

        match = file_entry["matches"][0]
        self.assertEqual(match["subsystem"], "frontend-primitives")
        self.assertEqual(
            match["contract"],
            "docs/release-control/v6/internal/subsystems/frontend-primitives.md",
        )
        self.assertEqual(match["lane_context"]["lane_id"], "L8")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "route-shell-and-operations",
        )

    def test_lookup_paths_assigns_unified_resource_metrics_targets_runtime(self) -> None:
        result = lookup_paths(["internal/unifiedresources/metrics_targets.go"])
        self.assertEqual(result["unowned_runtime_files"], [])

        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(len(file_entry["matches"]), 1)

        match = file_entry["matches"][0]
        self.assertEqual(match["subsystem"], "unified-resources")
        self.assertEqual(match["contract"], "docs/release-control/v6/internal/subsystems/unified-resources.md")
        self.assertEqual(match["lane_context"]["lane_id"], "L13")
        self.assertEqual(match["verification_requirement"]["id"], "metrics-target-runtime")
        self.assertEqual(
            match["verification_requirement"]["exact_files"],
            [
                "internal/unifiedresources/metrics_targets_test.go",
                "internal/unifiedresources/metrics_test.go",
            ],
        )

    def test_lookup_paths_assigns_unified_resource_platform_registry_runtime(self) -> None:
        result = lookup_paths(["internal/unifiedresources/registry.go"])
        self.assertEqual(result["unowned_runtime_files"], [])

        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(len(file_entry["matches"]), 1)

        match = file_entry["matches"][0]
        self.assertEqual(match["subsystem"], "unified-resources")
        self.assertEqual(match["contract"], "docs/release-control/v6/internal/subsystems/unified-resources.md")
        self.assertEqual(match["lane_context"]["lane_id"], "L13")
        self.assertEqual(match["verification_requirement"]["id"], "platform-registry-runtime")
        self.assertEqual(
            match["verification_requirement"]["exact_files"],
            [
                "internal/monitoring/issue1595_collection_trust_test.go",
                "internal/monitoring/issue1913_host_continuity_test.go",
                "internal/unifiedresources/action_request_identity_test.go",
                "internal/unifiedresources/availability_link_test.go",
                "internal/unifiedresources/history_identity_test.go",
                "internal/unifiedresources/kubernetes_registry_test.go",
                "internal/unifiedresources/pbs_pmg_registry_test.go",
                "internal/unifiedresources/registry_merge_policy_test.go",
                "internal/unifiedresources/registry_test.go",
                "internal/unifiedresources/resolve_test.go",
                "internal/unifiedresources/resource_operator_state_policy_test.go",
                "internal/unifiedresources/snapshot_source_filter_test.go",
                "internal/unifiedresources/store_history_index_test.go",
                "internal/unifiedresources/store_test.go",
            ],
        )

    def test_lookup_paths_assigns_unified_resource_kubernetes_capabilities_runtime(self) -> None:
        result = lookup_paths(["internal/unifiedresources/kubernetes_capabilities.go"])
        self.assertEqual(result["unowned_runtime_files"], [])

        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(len(file_entry["matches"]), 1)

        match = file_entry["matches"][0]
        self.assertEqual(match["subsystem"], "unified-resources")
        self.assertEqual(match["contract"], "docs/release-control/v6/internal/subsystems/unified-resources.md")
        self.assertEqual(match["lane_context"]["lane_id"], "L13")
        self.assertEqual(match["verification_requirement"]["id"], "platform-registry-runtime")
        self.assertEqual(
            match["verification_requirement"]["exact_files"],
            [
                "internal/monitoring/issue1595_collection_trust_test.go",
                "internal/monitoring/issue1913_host_continuity_test.go",
                "internal/unifiedresources/action_request_identity_test.go",
                "internal/unifiedresources/availability_link_test.go",
                "internal/unifiedresources/history_identity_test.go",
                "internal/unifiedresources/kubernetes_registry_test.go",
                "internal/unifiedresources/pbs_pmg_registry_test.go",
                "internal/unifiedresources/registry_merge_policy_test.go",
                "internal/unifiedresources/registry_test.go",
                "internal/unifiedresources/resolve_test.go",
                "internal/unifiedresources/resource_operator_state_policy_test.go",
                "internal/unifiedresources/snapshot_source_filter_test.go",
                "internal/unifiedresources/store_history_index_test.go",
                "internal/unifiedresources/store_test.go",
            ],
        )

    def test_lookup_paths_reports_dependent_contract_updates_for_shared_canonical_file(self) -> None:
        result = lookup_paths(["internal/unifiedresources/views.go"])
        file_entry = result["files"][0]
        self.assertEqual(
            {contract["subsystem"] for contract in file_entry["dependent_contract_updates"]},
            {"monitoring"},
        )
        monitoring_contract = file_entry["dependent_contract_updates"][0]
        self.assertEqual(
            monitoring_contract["matched_reference_details"],
            [
                _contract_reference(
                    "docs/release-control/v6/internal/subsystems/monitoring.md",
                    "12. `internal/unifiedresources/views.go`",
                    "internal/unifiedresources/views.go",
                ),
                _contract_reference(
                    "docs/release-control/v6/internal/subsystems/monitoring.md",
                    "3. Add typed read access through `internal/unifiedresources/views.go`",
                    "internal/unifiedresources/views.go",
                ),
            ],
        )
        self.assertEqual(
            {contract["subsystem"] for contract in result["required_contract_updates"]},
            {"monitoring", "unified-resources"},
        )

    def test_lookup_paths_reports_contract_focus_for_shared_api_runtime_file(self) -> None:
        result = lookup_paths(["internal/api/ai_handler.go"])
        file_entry = result["files"][0]
        by_subsystem = {match["subsystem"]: match for match in file_entry["matches"]}
        ai_runtime_expected = [
            _contract_reference(
                "docs/release-control/v6/internal/subsystems/ai-runtime.md",
                "3. `internal/api/ai_handler.go`",
                "internal/api/ai_handler.go",
            ),
            _contract_reference(
                "docs/release-control/v6/internal/subsystems/ai-runtime.md",
                "36. `internal/api/ai_handler.go` shared with `api-contracts`",
                "internal/api/ai_handler.go",
            ),
            _contract_reference(
                "docs/release-control/v6/internal/subsystems/ai-runtime.md",
                "3. Add or change Assistant chat request flow through `internal/api/ai_handler.go`",
                "internal/api/ai_handler.go",
            ),
        ]
        api_contracts_expected = [
            _contract_reference(
                "docs/release-control/v6/internal/subsystems/api-contracts.md",
                "64. `internal/api/ai_handler.go` shared with `ai-runtime`",
                "internal/api/ai_handler.go",
            ),
            _contract_reference(
                "docs/release-control/v6/internal/subsystems/api-contracts.md",
                "23. Keep hosted AI settings bootstrap on the shared API contract",
                "internal/api/ai_handler.go",
            ),
            _contract_reference(
                "docs/release-control/v6/internal/subsystems/api-contracts.md",
                "24. Keep post-boot AI enablement contract-backed on the shared AI/mobile approval surface",
                "internal/api/ai_handler.go",
            ),
        ]

        self.assertEqual(
            by_subsystem["ai-runtime"]["matched_contract_references"],
            ai_runtime_expected,
        )
        self.assertEqual(
            by_subsystem["api-contracts"]["matched_contract_references"],
            api_contracts_expected,
        )
        self.assertEqual(
            by_subsystem["api-contracts"]["ownership_basis"],
            {"type": "owned-prefix", "value": "internal/api/"},
        )

    def test_lookup_paths_lean_mode_trims_status_payload_but_keeps_contract_focus(self) -> None:
        result = lookup_paths(["internal/api/ai_handler.go"], lean=True)
        self.assertNotIn("scope", result)
        self.assertNotIn("status_summary", result)

        file_entry = result["files"][0]
        by_subsystem = {match["subsystem"]: match for match in file_entry["matches"]}
        api_match = by_subsystem["api-contracts"]
        self.assertEqual(api_match["lane_context"]["lane_id"], "L6")
        self.assertEqual(api_match["lane_context"]["open_decision_ids"], [])
        self.assertIn("paid-feature-entitlement-gating", api_match["lane_context"]["release_gate_ids"])
        self.assertEqual(
            [reference["line"] for reference in api_match["matched_contract_references"]],
            [
                _contract_reference(
                    "docs/release-control/v6/internal/subsystems/api-contracts.md",
                    "64. `internal/api/ai_handler.go` shared with `ai-runtime`",
                    "internal/api/ai_handler.go",
                )["line"],
                _contract_reference(
                    "docs/release-control/v6/internal/subsystems/api-contracts.md",
                    "23. Keep hosted AI settings bootstrap on the shared API contract",
                    "internal/api/ai_handler.go",
                )["line"],
                _contract_reference(
                    "docs/release-control/v6/internal/subsystems/api-contracts.md",
                    "24. Keep post-boot AI enablement contract-backed on the shared AI/mobile approval surface",
                    "internal/api/ai_handler.go",
                )["line"],
            ],
        )

    def test_render_pretty_shows_contract_focus_for_lean_lookup(self) -> None:
        rendered = render_pretty(lookup_paths(["internal/api/ai_handler.go"], lean=True))
        self.assertIn(
            "contract focus: "
            f"{_contract_reference('docs/release-control/v6/internal/subsystems/api-contracts.md', '64. `internal/api/ai_handler.go` shared with `ai-runtime`', 'internal/api/ai_handler.go')['heading']} "
            f"@L{_contract_reference('docs/release-control/v6/internal/subsystems/api-contracts.md', '64. `internal/api/ai_handler.go` shared with `ai-runtime`', 'internal/api/ai_handler.go')['line']}: "
            "internal/api/ai_handler.go",
            rendered,
        )
        self.assertIn(
            "contract focus: "
            f"{_contract_reference('docs/release-control/v6/internal/subsystems/ai-runtime.md', '3. `internal/api/ai_handler.go`', 'internal/api/ai_handler.go')['heading']} "
            f"@L{_contract_reference('docs/release-control/v6/internal/subsystems/ai-runtime.md', '3. `internal/api/ai_handler.go`', 'internal/api/ai_handler.go')['line']}: "
            "internal/api/ai_handler.go",
            rendered,
        )

    def test_lookup_paths_maps_unified_agent_runtime_to_agent_lifecycle(self) -> None:
        result = lookup_paths(["internal/hostagent/agent.go"])
        self.assertEqual(result["unowned_runtime_files"], [])

        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(len(file_entry["matches"]), 1)

        match = file_entry["matches"][0]
        self.assertEqual(match["subsystem"], "agent-lifecycle")
        self.assertEqual(match["contract"], "docs/release-control/v6/internal/subsystems/agent-lifecycle.md")
        self.assertEqual(match["lane_context"]["lane_id"], "L16")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "unified-agent-runtime",
        )
        self.assertEqual(
            match["verification_requirement"]["exact_files"],
            [
                "internal/agentupdate/coverage_test.go",
                "internal/api/agent_report_decode_io_stamp_compat_test.go",
                "internal/hostagent/action_runner_client_test.go",
                "internal/hostagent/agent_flushbuffer_test.go",
                "internal/hostagent/agent_metrics_test.go",
                "internal/hostagent/agent_new_test.go",
                "internal/hostagent/availability_test.go",
                "internal/hostagent/command_client_test.go",
                "internal/hostagent/commands_deploy_test.go",
                "internal/hostagent/commands_host_update_test.go",
                "internal/hostagent/commands_storage_cleanup_test.go",
                "internal/hostagent/docker_lifecycle_test.go",
                "internal/hostagent/enroll_test.go",
                "internal/hostagent/issue1595_sas_collection_test.go",
                "internal/hostagent/observer_delivery_test.go",
                "internal/hostagent/package_updates_test.go",
                "internal/hostagent/privilege_helper_client_test.go",
                "internal/hostagent/send_report_test.go",
                "internal/hostagent/smartctl_standby_guard_test.go",
                "internal/hostagent/storage_cleanup_test.go",
                "internal/hostagent/unraid_test.go",
                "pkg/agents/host/report_io_counters_collected_at_test.go",
                "pkg/agents/host/report_test.go",
            ],
        )

    def test_lookup_paths_maps_proxmox_setup_runtime_to_agent_lifecycle(self) -> None:
        result = lookup_paths(["internal/hostagent/proxmox_setup.go"])
        self.assertEqual(result["unowned_runtime_files"], [])

        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(len(file_entry["matches"]), 1)

        match = file_entry["matches"][0]
        self.assertEqual(match["subsystem"], "agent-lifecycle")
        self.assertEqual(match["contract"], "docs/release-control/v6/internal/subsystems/agent-lifecycle.md")
        self.assertEqual(match["lane_context"]["lane_id"], "L16")
        self.assertEqual(
            match["verification_requirement"]["id"],
            "proxmox-unified-agent-setup-runtime",
        )
        self.assertEqual(
            match["verification_requirement"]["exact_files"],
            [
                "internal/hostagent/proxmox_setup_network_coverage_test.go",
                "internal/hostagent/proxmox_setup_test.go",
            ],
        )

    def test_lookup_paths_maps_agentupdate_runtime_to_agent_lifecycle(self) -> None:
        result = lookup_paths(["internal/agentupdate/update.go"])
        self.assertEqual(result["unowned_runtime_files"], [])

        file_entry = result["files"][0]
        self.assertEqual(file_entry["classification"], "runtime")
        self.assertEqual(len(file_entry["matches"]), 1)

        match = file_entry["matches"][0]
        self.assertEqual(match["subsystem"], "agent-lifecycle")
        self.assertEqual(match["contract"], "docs/release-control/v6/internal/subsystems/agent-lifecycle.md")
        self.assertEqual(match["lane_context"]["lane_id"], "L16")
        self.assertEqual(match["verification_requirement"]["id"], "agent-update-runtime")
        self.assertEqual(
            match["verification_requirement"]["exact_files"],
            [
                "internal/agentupdate/coverage_test.go",
                "internal/agentupdate/update_hostagent_integration_test.go",
                "internal/agentupdate/update_http_test.go",
                "internal/agentupdate/update_recovery_test.go",
            ],
        )


if __name__ == "__main__":
    unittest.main()
