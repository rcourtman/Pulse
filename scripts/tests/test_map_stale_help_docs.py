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

    def test_map_doc_matches_server_clock_anchoring_in_runtime_source(self) -> None:
        doc = (ROOT / "docs/MAP.md").read_text(encoding="utf-8")
        normalized = " ".join(doc.split())
        surface_src = (
            ROOT
            / "frontend-modern/src/features/infrastructureMap/InfrastructureMapSurface.tsx"
        ).read_text(encoding="utf-8")
        model_src = (
            ROOT
            / "frontend-modern/src/features/infrastructureMap/infrastructureMapModel.ts"
        ).read_text(encoding="utf-8")
        drawer_src = (
            ROOT
            / "frontend-modern/src/features/infrastructureMap/InfrastructureMapDrawer.tsx"
        ).read_text(encoding="utf-8")

        self.assertIn("useServerClockOffsetMs()", surface_src)
        self.assertIn("setFreshnessNowMs(getServerNow())", surface_src)
        self.assertIn("const nowMs = options?.nowMs ?? getServerNow();", model_src)
        self.assertIn("formatBackupAge = (iso?: string, nowMs = getServerNow())", drawer_src)

        for phrase in (
            "Map freshness checks, the `Last sample <age>` pill, and inspector backup ages measure elapsed time against live Pulse server wall time",
            "same-origin non-cached HTTP `Date` headers and WebSocket `pong` timestamps",
            "re-evaluating as soon as a server clock sample arrives",
            "Published releases through `v6.10.0` do not yet include this server-clock anchoring",
        ):
            with self.subTest(phrase=phrase):
                self.assertIn(phrase, normalized)


if __name__ == "__main__":
    unittest.main()
