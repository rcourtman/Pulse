#!/usr/bin/env python3
"""Bind Machines collection-error Help in FAQ.md to standalone Machines source.

Documentation consistency check only, not a live agent or browser runtime test.
"""

from pathlib import Path
import unittest


ROOT = Path(__file__).resolve().parents[2]


def read_text(rel: str) -> str:
    return (ROOT / rel).read_text(encoding="utf-8")


def norm(text: str) -> str:
    return " ".join(text.split())


class StandaloneMachinesCollectionErrorHelpDocsTest(unittest.TestCase):
    def test_faq_documents_machines_collection_errors_and_matches_mirror(self):
        faq = read_text("docs/FAQ.md")
        mirror = read_text("frontend-modern/public/docs/FAQ.md")
        self.assertEqual(faq, mirror, "docs/FAQ.md and public mirror must stay byte-identical")

        section = norm(
            faq.split("### No data showing?\n", 1)[1].split("\n### ", 1)[0]
        )
        for phrase in (
            "`Agent collection failed for <host>`",
            "`Agent authentication failed.` means Pulse refused its token",
            "**Collection error** or **Poll failed**: Pulse tried and got an error",
            "When Pulse loses contact with a source, it keeps the last values it received on screen and marks them. They are last known, not current.",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, section)

        staleness = read_text("frontend-modern/src/features/standalone/standaloneStaleness.ts")
        for marker in (
            "const COLLECTION_ERROR_AGENT_STATUSES = new Set(['error', 'failed', 'unauthorized']);",
            "const COLLECTION_ERROR_LABEL = 'Collection error';",
            "'Agent authentication failed.'",
            "'Agent collection failed.'",
            "Agent collection failed for ${list}. CPU, memory, disk, and sensor readings shown are last known values until collection recovers.",
            "label: notice.kind === 'collection-error' ? COLLECTION_ERROR_LABEL : 'Stale'",
        ):
            with self.subTest(source="standaloneStaleness.ts", marker=marker):
                self.assertIn(marker, staleness)

        table = read_text("frontend-modern/src/features/standalone/AgentsMachinesTable.tsx")
        for marker in (
            'data-testid="agent-machines-collection-error-banner"',
            'data-agent-machine-freshness={notice().kind}',
            "notice().kind === 'collection-error' ? 'error' : 'stale'",
            "'host agent collection failed'",
        ):
            with self.subTest(source="AgentsMachinesTable.tsx", marker=marker):
                self.assertIn(marker, table)

        model = read_text("frontend-modern/src/features/standalone/agentMachineTableModel.ts")
        self.assertIn("'stale data'", model)


if __name__ == "__main__":
    unittest.main()
