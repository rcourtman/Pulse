"""Check that equal PBS readbacks do not hide common inventory loss."""

import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "memory"))
from summarize_release_memory import backup_inventory_limits


def evidence(configured, fast=80, archive=70):
    return {
        "pve_archive_inventory": {"rows_by_content": {"backup": 36}},
        "total_pbs_snapshots": configured,
        "backups_readback": {
            "pve": {"status": "observed", "rows": 36},
            "pbs": {
                "status": "observed", "rows": fast + archive,
                "rows_by_datastore": {
                    "footprint-pbs1": {"store-fast": fast, "store-archive": archive},
                },
            },
        },
    }


class PBSInventoryLimitsTest(unittest.TestCase):
    def test_equal_partial_counts_do_not_establish_full_fixture_inventory(self):
        baseline = evidence(300)
        candidate = evidence(300)
        self.assertEqual(backup_inventory_limits(baseline, candidate), [
            "PBS snapshots: both builds served 150 rows, but each fixture configured 300 snapshots.",
        ])

    def test_equal_counts_must_match_each_arms_fixture(self):
        self.assertEqual(backup_inventory_limits(evidence(150), evidence(300)), [
            "PBS snapshots: candidate served 150 rows from a fixture with 300 configured snapshots.",
        ])

    def test_equal_full_readback_remains_comparable(self):
        self.assertEqual(backup_inventory_limits(evidence(150), evidence(150)), [])

    def test_excess_readback_is_also_a_mismatch(self):
        self.assertEqual(backup_inventory_limits(evidence(120), evidence(120)), [
            "PBS snapshots: both builds served 150 rows, but each fixture configured 120 snapshots.",
        ])

    def test_legacy_or_invalid_fixture_count_does_not_invent_loss(self):
        self.assertEqual(backup_inventory_limits(evidence(None), evidence(True)), [])
        self.assertEqual(backup_inventory_limits(evidence(-1), evidence(None)), [])


if __name__ == "__main__":
    unittest.main()
