#!/usr/bin/env python3
"""Verify Docker Help documents shared-network Manual update protection (#7169)."""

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
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, doc)

        badge_src = (
            ROOT / "frontend-modern/src/components/shared/ContainerUpdateBadge.tsx"
        ).read_text(encoding="utf-8")
        self.assertIn("state.isSharedNetwork() ? 'Manual' : 'Update'", badge_src)

        summary_src = (
            ROOT / "frontend-modern/src/components/Infrastructure/ResourceDetailSummary.tsx"
        ).read_text(encoding="utf-8")
        self.assertIn("item.reasonCode === 'docker_network_shared'", summary_src)

        executor_src = (
            ROOT / "internal/api/docker_container_action_executor.go"
        ).read_text(encoding="utf-8")
        self.assertIn("ActionRefusalDockerNetworkShared", executor_src)


if __name__ == "__main__":
    unittest.main()
