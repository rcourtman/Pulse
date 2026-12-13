import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]


class MapStaleHelpDocsTest(unittest.TestCase):
    def test_map_doc_and_public_copy_stay_identical(self) -> None:
        doc = (ROOT / "docs/MAP.md").read_text(encoding="utf-8")
        public_doc = (ROOT / "frontend-modern/public/docs/MAP.md").read_text(
            encoding="utf-8"
        )
        self.assertEqual(doc, public_doc)

    def test_map_doc_explains_stale_readings_and_false_green_prevention(self) -> None:
        doc = (ROOT / "docs/MAP.md").read_text(encoding="utf-8")
        self.assertIn("Some map collections failed.", doc)
        self.assertIn("POLL ERR", doc)
        self.assertIn("Collection error", doc)
        self.assertIn("Some map readings are stale.", doc)
        self.assertIn("Map readings are stale.", doc)
        self.assertIn("never shows a\ngreen healthy dot", doc)
        self.assertIn("last received report", doc)
        self.assertIn("**Hide names**", doc)
        self.assertIn("clears automatically once fresh telemetry arrives", doc)


if __name__ == "__main__":
    unittest.main()
