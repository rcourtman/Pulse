#!/usr/bin/env python3
"""Verify Docker Help documents shared-network, replacement verification, and rollback/cleanup safety (#7169, #7177, #7196)."""

from pathlib import Path
import unittest


ROOT = Path(__file__).resolve().parents[2]


def norm(text: str) -> str:
    return " ".join(text.split())


class DockerSharedNetworkUpdateDocsTest(unittest.TestCase):
    def test_docker_help_documents_shared_network_manual_update_and_matches_mirror(
        self,
    ) -> None:
        source_path = ROOT / "docs/DOCKER.md"
        mirror_path = ROOT / "frontend-modern/public/docs/DOCKER.md"
        self.assertEqual(source_path.read_bytes(), mirror_path.read_bytes())

        doc = norm(source_path.read_text(encoding="utf-8"))
        for phrase in (
            "**Shared-network containers** (`v6.12.0`+)",
            "including a stopped sibling",
            "`network_mode: container:...`",
            "direct in-place update for the network-provider container",
            "Replacing it alone would disconnect its clients",
            "In **Docker → Overview** and the container drawer's **Image update** row, Pulse shows a **Manual** badge",
            "(`docker_network_shared`)",
            "recreate the dependent containers against its new network",
            "suppresses the duplicate update warning beside the container name",
            "Active alert filters and the container drawer still keep every matched alert",
            "shows the refusal explanation immediately in its tooltip without needing a second hover",
            "`target_state_changed`",
            "verify the replacement's image ID matches the pulled image before startup",
            "both delayed and periodic cleanup re-inspect the exact container ID without force",
            "keep the backup if it was renamed, started after the update, is running",
            "before pulling and again after the pull before stopping the container",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, doc)

        badge_src = (
            ROOT / "frontend-modern/src/components/shared/ContainerUpdateBadge.tsx"
        ).read_text(encoding="utf-8")
        self.assertIn("state.isSharedNetwork() ? 'Manual' : 'Update'", badge_src)
        self.assertIn("showPressedTooltip(state.buttonTooltip(), target)", badge_src)

        table_src = (
            ROOT / "frontend-modern/src/features/docker/DockerContainersTable.tsx"
        ).read_text(encoding="utf-8")
        self.assertIn("alert.type !== 'docker-container-update'", table_src)

        summary_src = (
            ROOT / "frontend-modern/src/components/Infrastructure/ResourceDetailSummary.tsx"
        ).read_text(encoding="utf-8")
        self.assertIn("item.reasonCode === 'docker_network_shared'", summary_src)

        executor_src = (
            ROOT / "internal/api/docker_container_action_executor.go"
        ).read_text(encoding="utf-8")
        self.assertIn("ActionRefusalDockerNetworkShared", executor_src)

        updater_src = (
            ROOT / "internal/dockeragent/container_update.go"
        ).read_text(encoding="utf-8")
        self.assertIn("agentexec.ActionRefusalTargetStateChanged", updater_src)

        cleanup_src = (
            ROOT / "internal/dockeragent/cleanup.go"
        ).read_text(encoding="utf-8")
        self.assertIn("backupRetainedByOperator", cleanup_src)
        self.assertIn("a.docker.ContainerRemove(callCtx, c.ID, dockerContainerRemoveOptions{})", cleanup_src)

        agentexec_types = (
            ROOT / "internal/agentexec/types.go"
        ).read_text(encoding="utf-8")
        self.assertIn("ActionRefusalTargetStateChanged", agentexec_types)
        self.assertIn('"target_state_changed"', agentexec_types)


if __name__ == "__main__":
    unittest.main()
