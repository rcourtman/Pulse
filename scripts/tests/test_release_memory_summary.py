#!/usr/bin/env python3
"""Check launch parity and the release memory summary's observations."""

import importlib.util
from http.server import BaseHTTPRequestHandler, HTTPServer
import io
import json
import os
import subprocess
from contextlib import redirect_stdout
from pathlib import Path
import tempfile
import threading
import unittest


ROOT = Path(__file__).resolve().parents[2]
SPEC = importlib.util.spec_from_file_location(
    "summarize_release_memory", ROOT / "scripts/memory/summarize_release_memory.py"
)
summary = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(summary)

HEADER = "elapsed_s\trss_kib\tgo_heap_kib\tgo_other_kib\tanon_other_kib\tfile_kib\tcpu_ticks\twrite_bytes\twchar_bytes\n"
STABLE_TAG, BASELINE_SHA, CANDIDATE_SHA = "v6.8.0", "a" * 40, "b" * 40
SOURCE_ARGS = (STABLE_TAG, BASELINE_SHA, CANDIDATE_SHA)
SOURCE_GIT_SHIM = r'''git() {
  [[ "$1" == -C ]] || return 2
  case "${2##*/}" in
    stable) sha="$PULSE_TEST_BASELINE_SHA" ;;
    main) sha="$PULSE_TEST_CANDIDATE_SHA" ;;
    *) return 2 ;;
  esac
  case "$3 $4 $5" in
    "rev-parse --verify HEAD") printf '%s\n' "$sha" ;;
    "diff --quiet HEAD") [[ "$6" == -- && "${2##*/}" != "${PULSE_TEST_DIRTY_SOURCE-}" ]] ;;
    *) return 2 ;;
  esac
}
export -f git
'''


def source_env():
    return {"PULSE_TEST_BASELINE_SHA": BASELINE_SHA, "PULSE_TEST_CANDIDATE_SHA": CANDIDATE_SHA}


def samples(rss_kib, ticks_per_s, write_bytes_per_s, io=True, rss_hwm=None, end=900, interval=15):
    rows = [HEADER if rss_hwm is None else HEADER.rstrip("\n") + "\trss_hwm_kib\n"]
    for elapsed in range(0, end + 1, interval):
        write = str(write_bytes_per_s * elapsed) if io else ""
        wchar = str(2 * write_bytes_per_s * elapsed) if io else ""
        row = f"{elapsed}\t{rss_kib}\t50000\t10000\t20000\t30000\t{ticks_per_s * elapsed}\t{write}\t{wchar}"
        if rss_hwm is not None:
            row += f"\t{rss_hwm(elapsed)}"
        rows.append(row + "\n")
    return "".join(rows)


def select_samples(raw, keep):
    header, *rows = raw.splitlines(keepends=True)
    return header + "".join(row for row in rows if keep(int(row.split("\t", 1)[0])))


def archive_stats(window_s=300):
    return {
        "storage": "nfs-backups",
        "rows_by_content": {"backup": 840, "iso": 24, "vztmpl": 24},
        "body_bytes": 144000,
        "body_sha256": "c" * 64,
        "window_s": window_s,
        "nodes": {"pve1": {"responses": 10, "steady_responses": 6}},
    }


class ReleaseMemorySummaryTests(unittest.TestCase):
    def run_summary(self, baseline, candidate, estate=None, agents=None, env=None, duration=900, interval=15,
                    wait_statuses=(), child_wait_statuses=None, proxmox=None, backups=None, profiles=None):
        with tempfile.TemporaryDirectory() as tmp:
            out = Path(tmp)
            (out / "samples-baseline.tsv").write_text(baseline)
            (out / "samples-candidate.tsv").write_text(candidate)
            (out / "clk_tck").write_text("100\n")
            if estate:
                (out / "estate").write_text(estate + "\n")
            for label, stats in (agents or {}).items():
                (out / f"agents-{label}.json").write_text(json.dumps(stats))
            for label, stats in (proxmox or {}).items():
                (out / f"proxmox-{label}.json").write_text(json.dumps(stats))
            for label, inventory in (backups or {}).items():
                (out / f"proxmox-backups-{label}.json").write_text(json.dumps(inventory))
            for label, status in (child_wait_statuses or {}).items():
                (out / f"run-{label}-wait.json").write_text(json.dumps(status))
            for name, data in (profiles or {}).items():
                (out / name).write_text(data)
            saved = {key: os.environ.get(key) for key in (env or {})}
            os.environ.update(env or {})
            try:
                with redirect_stdout(io.StringIO()):
                    code = summary.main(["summarize", str(out), str(duration), str(interval), *map(str, wait_statuses)])
            finally:
                for key, value in saved.items():
                    if value is None:
                        os.environ.pop(key, None)
                    else:
                        os.environ[key] = value
            return code, json.loads((out / "result.json").read_text()), (out / "summary.md").read_text()

    def test_agents_estate_reports_traffic_and_can_skip_the_gate(self):
        stats = {
            "agents": 30, "docker_agents": 6, "containers_per_docker_agent": 40, "interval_s": 30,
            "accepted": {"host": 900, "docker": 180}, "failed": {"host": 1, "docker": 0},
            "dashboard": {"connects": 1, "messages": 452, "bytes": 3 * 1024 * 1024,
                          "state_messages": 450, "state_updates": 449},
        }
        code, result, text = self.run_summary(
            samples(130000, 25, 0), samples(170000, 25, 0), estate="agents",
            agents={"baseline": stats, "candidate": stats}, env={"PULSE_MEMORY_GATE": "0"},
            profiles={"collected-inuse_space.txt": "live fixture", "collected-alloc_space.txt.partial": "unfinished"},
        )
        self.assertIn("Surviving bytes:\n\n```\nlive fixture", text)
        self.assertIn("Lifetime allocations: unavailable.", text)
        self.assertNotIn("unfinished", text)
        self.assertEqual(code, 0)
        self.assertTrue(result["exceeded"])
        self.assertFalse(result["regressed"])
        self.assertIn("(agents estate)", text)
        self.assertIn("Reported only: this estate does not gate.", text)
        self.assertIn("| Host reports accepted | 900 | 900 |", text)
        self.assertIn("| Dashboard MiB received | 3.0 | 3.0 |", text)
        self.assertIn("| Dashboard application messages | 452 | 452 |", text)
        self.assertIn("| Dashboard state messages | 450 | 450 |", text)
        self.assertIn("| Dashboard state updates | 449 | 449 |", text)
        self.assertIn("| Agents with repeated host report acceptance | n/a | n/a |", text)
        self.assertIn("| Agents with repeated host state advances | n/a | n/a |", text)
        self.assertIn("Host state-advance counts are unavailable", text)
        self.assertNotIn("Mock mode keeps", text)

    @staticmethod
    def memstats(heap_alloc, heap_idle, heap_released, next_gc, total_alloc, num_gc):
        # The tail of /debug/pprof/heap?debug=1: profile text, then MemStats.
        return (
            "heap profile: 1: 2 [3: 4] @ heap/1048576\n"
            "# runtime.MemStats\n"
            f"# Alloc = {heap_alloc}\n# TotalAlloc = {total_alloc}\n# Sys = 1\n"
            f"# HeapAlloc = {heap_alloc}\n# HeapSys = 1\n# HeapIdle = {heap_idle}\n"
            f"# HeapInuse = 1\n# HeapReleased = {heap_released}\n# HeapObjects = 1\n"
            f"# NextGC = {next_gc}\n# LastGC = 1\n"
            "# PauseNs = [1 2 3]\n"
            f"# NumGC = {num_gc}\n# NumForcedGC = 0\n# DebugGC = false\n"
        )

    def test_runtime_heap_counters_separate_live_heap_from_churn(self):
        mib = 1024 * 1024
        code, result, text = self.run_summary(
            samples(130000, 25, 0), samples(140000, 25, 0), estate="agents", env={"PULSE_MEMORY_GATE": "0"},
            profiles={
                "memstats-baseline.txt": self.memstats(30 * mib, 10 * mib, 6 * mib, 40 * mib, 900 * mib, 120),
                "memstats-candidate.txt": self.memstats(34 * mib, 15 * mib, 6 * mib, 40 * mib, 1500 * mib, 180),
            },
        )
        self.assertEqual(code, 0)
        self.assertEqual(result["runtime_heap"], {
            "baseline": {"next_gc_bytes": 40 * mib, "heap_alloc_bytes": 30 * mib,
                         "heap_idle_retained_bytes": 4 * mib, "total_alloc_bytes": 900 * mib, "num_gc": 120},
            "candidate": {"next_gc_bytes": 40 * mib, "heap_alloc_bytes": 34 * mib,
                          "heap_idle_retained_bytes": 9 * mib, "total_alloc_bytes": 1500 * mib, "num_gc": 180},
        })
        self.assertIn("### Go runtime heap counters", text)
        self.assertIn("| GC heap goal (from the heap live at the last collection) | MiB | 40.0 | 40.0 | +0.0 |", text)
        self.assertIn("| Idle heap spans not returned to the OS | MiB | 4.0 | 9.0 | +5.0 |", text)
        self.assertIn("| Allocated since start | MiB | 900.0 | 1500.0 | +600.0 |", text)
        self.assertIn("| Completed GC cycles | count | 120 | 180 | +60 |", text)

    def test_unusable_runtime_heap_reads_are_unavailable_not_zero(self):
        mib = 1024 * 1024
        incomplete = self.memstats(30 * mib, 10 * mib, 6 * mib, 40 * mib, 900 * mib, 120).replace("# NumGC", "# Num")
        released_past_idle = self.memstats(30 * mib, 6 * mib, 10 * mib, 40 * mib, 900 * mib, 120)
        for profiles in ({}, {"memstats-baseline.txt": incomplete,
                              "memstats-candidate.txt.partial": released_past_idle},
                         {"memstats-baseline.txt": released_past_idle}):
            with self.subTest(files=sorted(profiles)):
                code, result, text = self.run_summary(
                    samples(130000, 25, 0), samples(130000, 25, 0), profiles=profiles,
                )
                self.assertEqual(code, 0)
                self.assertEqual(result["runtime_heap"], {"baseline": None, "candidate": None})
                self.assertIn("| Completed GC cycles | count | n/a | n/a | n/a |", text)
                self.assertIn("| GC heap goal (from the heap live at the last collection) | MiB | n/a | n/a | n/a |",
                              text)

    def test_equal_repeated_agent_coverage_can_hide_unequal_applied_work(self):
        def stats(host_total, host_min):
            return {
                "agents": 2, "docker_agents": 1, "containers_per_docker_agent": 40, "interval_s": 30,
                "accepted": {"host": 60, "docker": 30}, "failed": {"host": 0, "docker": 0},
                "dashboard": {"connects": 1, "messages": 90, "bytes": 1024},
                "steady_traffic": {
                    "window_s": 300, "end_reached": True, "complete": True, "dashboard_state_updates": 41,
                    "reports": {
                        "host": {"expected": 2, "accepted": 20, "agents_with_repeated_acceptance": 2,
                                 "agents_with_repeated_state_advances": 2, "observed_state_advances": host_total,
                                 "min_state_advances_per_agent": host_min},
                        "docker": {"expected": 1, "accepted": 10, "agents_with_repeated_acceptance": 1,
                                   "agents_with_repeated_state_advances": 1, "observed_state_advances": 10,
                                   "min_state_advances_per_agent": 10},
                    },
                },
            }

        for total, fewest in ((10, 2), (20, 2), (20, 10)):
            differing = (total, fewest) != (20, 10)
            with self.subTest(total=total, fewest=fewest):
                code, result, text = self.run_summary(
                    samples(130000, 25, 0), samples(95000, 25, 0), estate="agents",
                    agents={"baseline": stats(20, 10), "candidate": stats(total, fewest)}, env={"PULSE_MEMORY_GATE": "0"},
                )
                self.assertEqual(code, 0)
                self.assertEqual(result["status"], "measured")
                self.assertEqual(bool(result["agent_comparison_limits"]), differing)
                self.assertIn("| Agents with repeated host state advances | 2/2 | 2/2 |", text)
                self.assertIn("Reported only: this estate does not gate.", text)
                if differing:
                    self.assertIn(f"| Observed host state advances | 20 | {total} |", text)
                    self.assertIn(f"| Fewest host state advances per agent | 10 | {fewest} |", text)
                    self.assertIn("does not establish memory use under equivalent agent load", text)

    def test_incomplete_agent_measurement_keeps_window_traffic_without_an_rss_verdict(self):
        stats = {
            "agents": 2, "docker_agents": 1, "containers_per_docker_agent": 40, "interval_s": 30,
            "accepted": {"host": 60, "docker": 30}, "failed": {"host": 0, "docker": 0},
            "dashboard": {"connects": 1, "messages": 90, "bytes": 1024, "state_updates": 89},
        }
        healthy = {
            "window_s": 300, "end_reached": True, "complete": True, "dashboard_state_updates": 41,
            "reports": {
                "host": {"expected": 2, "accepted": 20, "agents_with_repeated_acceptance": 2,
                         "agents_with_repeated_state_advances": 2},
                "docker": {"expected": 1, "accepted": 10, "agents_with_repeated_acceptance": 1},
            },
        }
        thin = {
            **healthy, "complete": False, "dashboard_state_updates": 0,
            "reports": {**healthy["reports"], "host": {
                "expected": 2, "accepted": 20, "agents_with_repeated_acceptance": 2,
                "agents_with_repeated_state_advances": 0,
            }},
        }
        code, result, text = self.run_summary(
            samples(130000, 25, 0), samples(95000, 25, 0), estate="agents",
            agents={"baseline": dict(stats, steady_traffic=healthy), "candidate": dict(stats, steady_traffic=thin)},
            env={"PULSE_MEMORY_GATE": "0"}, wait_statuses=(0, 1), child_wait_statuses={"candidate": {"driver_wait_status": 1}},
        )
        self.assertEqual(code, 1)
        self.assertEqual(result["status"], "incomplete")
        self.assertNotIn("rss_growth_kib", result)
        self.assertEqual(result["candidate_agents"]["steady_traffic"], thin)
        self.assertIn("Candidate run did not complete successfully", text)
        self.assertIn("| Agents with repeated host report acceptance | 2/2 (20 acceptances) | 2/2 (20 acceptances) |", text)
        self.assertIn("| Agents with repeated host state advances | 2/2 | 0/2 |", text)
        self.assertIn("| Agents with repeated docker state advances | n/a | n/a |", text)
        self.assertIn("| Dashboard state updates | 41 | 0 |", text)

    def test_legacy_frame_counts_are_not_reported_as_verified_state(self):
        stats = {
            "agents": 30, "docker_agents": 6, "containers_per_docker_agent": 40, "interval_s": 30,
            "accepted": {"host": 900, "docker": 180}, "failed": {"host": 0, "docker": 0},
            "dashboard": {"connects": 1, "messages": 450, "bytes": 3 * 1024 * 1024},
        }
        lines = "\n".join(summary.agent_lines(stats, stats))
        self.assertIn("| Dashboard application messages | 450 | 450 |", lines)
        self.assertIn("| Dashboard state messages | n/a | n/a |", lines)
        self.assertIn("| Dashboard state updates | n/a | n/a |", lines)

    def test_proxmox_reports_served_pbs_groups_without_inventing_legacy_coverage(self):
        legacy = {
            "pve_nodes": 3, "guests": 35, "pbs_instances": 2, "total_pbs_snapshots": 5200,
            "snapshots_per_group": 50, "pve_requests": 914, "pbs_requests": 210,
            "dashboard": {"connects": 1, "messages": 60, "bytes": 1024},
        }
        candidate = dict(legacy, pve_guests_observed=35,
                         pve_guests_recent=34, pve_guest_freshness_window_s=60, pbs_snapshot_group_coverage={
            "pbs1": {"store-fast": {"served_groups": 35, "expected_groups": 35},
                     "store-archive": {"served_groups": 17, "expected_groups": 17}},
            "pbs2": {"store-fast": {"served_groups": 35, "expected_groups": 35},
                     "store-archive": {"served_groups": 5, "expected_groups": 17}},
        })
        report, _ = summary.proxmox_report(legacy, candidate, 300)
        lines = "\n".join(report)
        self.assertIn("| PVE guests observed in dashboard state | n/a | 35 |", lines)
        self.assertIn("| PVE guests with recent poll sightings at measurement end | n/a | 34/35 (last 60 s) |", lines)
        self.assertIn("| PVE guest poll sightings during steady RSS sampling | n/a | n/a |", lines)
        self.assertIn("| PVE archive entries per response | n/a | n/a |", lines)
        self.assertIn("| PVE archive responses by node (all / steady) | n/a | n/a |", lines)
        self.assertIn("| PBS API requests | 210 | 210 |", lines)
        self.assertIn("| PBS snapshot groups served/configured (whole run) | n/a | 92/104 |", lines)
        self.assertIn("No same-window snapshot-listing evidence is available.", lines)
        self.assertIn("| PBS datastore status responses during steady RSS sampling | n/a | n/a |", lines)
        self.assertIn("not snapshots Pulse retained or displayed", lines)
        self.assertIn("| Pulse Backups API: PBS snapshot rows | n/a | n/a |", lines)

    def test_proxmox_backup_readback_distinguishes_empty_rows_from_failed_reads(self):
        responses = {
            "/api/backups/pve": (200, {"data": {"storageBackups": [{}]}, "meta": {"totalStorageBackups": 1}}),
            "/api/backups/pbs": (200, {"data": {"backups": []}, "meta": {"totalBackups": 0}}),
        }
        requests = []

        class Handler(BaseHTTPRequestHandler):
            def log_message(self, *args):
                pass

            def do_GET(self):
                requests.append(self.path)
                status, payload = responses[self.path]
                self.send_response(status)
                if status == 302:
                    self.send_header("Location", "/api/backups/pbs")
                self.end_headers()
                self.wfile.write(json.dumps(payload).encode())

        with HTTPServer(("127.0.0.1", 0), Handler) as server:
            worker = threading.Thread(target=server.serve_forever, daemon=True)
            worker.start()

            def collect():
                return json.loads(subprocess.check_output([
                    "python3", ROOT / "scripts/memory/read_backups_inventory.py", str(server.server_port),
                ], timeout=15))

            try:
                baseline = collect()
                rows = [
                    {"instance": "footprint-pbs1", "datastore": "store-fast"},
                    {"instance": "footprint-pbs2", "datastore": "store-fast"},
                    {"instance": "footprint-pbs1", "datastore": "store-archive"},
                    {"instance": "footprint-pbs1", "datastore": "store-fast"},
                ]
                responses["/api/backups/pbs"] = (200, {"data": {"backups": rows}, "meta": {"totalBackups": 4}})
                populated = collect()
                del rows[-1]["instance"]
                unattributed = collect()
                responses["/api/backups/pve"] = (302, {})
                responses["/api/backups/pbs"][1]["meta"]["totalBackups"] = 8
                candidate = collect()
            finally:
                server.shutdown()
                worker.join(timeout=5)
        self.assertEqual(requests, ["/api/backups/pve", "/api/backups/pbs"] * 4)
        self.assertEqual(baseline, {"pve": {"status": "observed", "rows": 1},
                                    "pbs": {"status": "observed", "rows": 0, "rows_by_datastore": {}}})
        self.assertEqual(populated["pbs"], {"status": "observed", "rows": 4, "rows_by_datastore": {
            "footprint-pbs1": {"store-fast": 2, "store-archive": 1},
            "footprint-pbs2": {"store-fast": 1},
        }})
        self.assertEqual(unattributed["pbs"], {"status": "observed", "rows": 4})
        self.assertEqual(candidate, {"pve": {"status": "http-unavailable", "http_status": 302},
                                     "pbs": {"status": "invalid-inventory"}})
        traffic = {
            "pve_nodes": 3, "guests": 35, "pbs_instances": 2, "total_pbs_snapshots": 5200,
            "snapshots_per_group": 50, "pve_requests": 914, "pbs_requests": 210,
            "dashboard": {"connects": 1, "messages": 60, "bytes": 1024},
        }
        files = {"baseline": baseline, "candidate": candidate}
        exit_code, result, report = self.run_summary(
            samples(100000, 10, 0), samples(130000, 10, 0), estate="proxmox",
            proxmox=dict.fromkeys(files, traffic), backups=files, env={"PULSE_MEMORY_GATE": "0"},
        )
        self.assertEqual(exit_code, 0)
        self.assertTrue(result["exceeded"])  # Readback must not erase adverse RSS.
        self.assertEqual(result["candidate_proxmox"]["backups_readback"], candidate)
        self.assertIn("| Pulse Backups API: PVE storage backup rows | 1 | unavailable (HTTP 302) |", report)
        self.assertIn("| Pulse Backups API: PBS snapshot rows | 0 | unavailable (invalid inventory) |", report)
        self.assertIn("PBS snapshots: no comparable readback (baseline: 0; candidate: unavailable (invalid inventory)).", report)

    def test_proxmox_rss_summary_flags_unequal_or_unpopulated_backup_inventory(self):
        traffic = {
            "pve_nodes": 3, "guests": 35, "pbs_instances": 2, "total_pbs_snapshots": 5200,
            "snapshots_per_group": 50, "pve_requests": 914, "pbs_requests": 210,
            "dashboard": {"connects": 1, "messages": 60, "bytes": 1024},
        }

        def counts(pve, pbs):
            return {"pve": {"status": "observed", "rows": pve},
                    "pbs": {"status": "observed", "rows": pbs,
                            "rows_by_datastore": {"footprint-pbs1": {"store-fast": pbs}} if pbs else {}}}

        redistributed = counts(840, 5200)
        redistributed["pbs"]["rows_by_datastore"] = {
            "footprint-pbs1": {"store-fast": 4000},
            "footprint-pbs2": {"store-archive": 1200},
        }
        legacy = counts(840, 5200)
        del legacy["pbs"]["rows_by_datastore"]
        incomplete = counts(840, 5200)
        incomplete["pbs"]["rows_by_datastore"]["footprint-pbs1"]["store-fast"] = 5199

        for base, cand, expected in (
            (counts(840, 0), counts(420, 0), (
                "PVE storage backups: served row counts differ (baseline: 840; candidate: 420).",
                "PBS snapshots: both reads succeeded but served zero rows",
            )),
            (counts(840, 5200), counts(840, 5200), ()),
            (counts(839, 5200), counts(839, 5200), (
                "PVE storage backups: both builds served 839 rows, but each shared archive contains 840 backup rows.",
            )),
            (counts(888, 5200), counts(888, 5200), (
                "PVE storage backups: both builds served 888 rows, but each shared archive contains 840 backup rows.",
            )),
            (counts(840, 5199), counts(840, 5199), (
                "PBS snapshots: both builds served 5199 rows, but each fixture configured 5200 snapshots.",
            )),
            (counts(840, 5200), redistributed, (
                "PBS snapshots: served row counts differ across 2 instance/datastore pairs despite equal totals",
            )),
            (counts(840, 5200), legacy, ("PBS snapshots: no comparable per-datastore readback",)),
            (counts(840, 5200), incomplete, ("PBS snapshots: no comparable per-datastore readback",)),
            (counts(840, 5200), {}, (
                "PVE storage backups: no comparable readback (baseline: 840; candidate: n/a).",
                "PBS snapshots: no comparable readback (baseline: 5200; candidate: n/a).",
            )),
        ):
            with self.subTest(expected=expected):
                exit_code, result, report = self.run_summary(
                    samples(130000, 10, 0), samples(100000, 10, 0), estate="proxmox",
                    proxmox=dict.fromkeys(("baseline", "candidate"), {**traffic, "pve_archive_inventory": archive_stats()}),
                    backups={"baseline": base, "candidate": cand}, env={"PULSE_MEMORY_GATE": "0"},
                )
                self.assertEqual(exit_code, 0)
                self.assertEqual(result["rss_growth_kib"], -30000)
                self.assertEqual("Backups inventory limits the comparison" in report, bool(expected))
                reasons = result["proxmox_comparison_limits"]["post_sample_backups_inventory"]
                self.assertEqual(len(reasons), len(expected))
                for reason in reasons:
                    self.assertIn(f"- {reason}\n", report)
                for note in expected:
                    self.assertIn(note, report)
                    self.assertTrue(any(note in reason for reason in reasons))
                self.assertIn("They do not establish backup freshness", report)

    def test_pve_archive_readback_uses_each_arms_fixture_and_reports_missing_evidence(self):
        inventories = (
            {"pve_archive_inventory": archive_stats()},
            {"pve_archive_inventory": {"rows_by_content": {"backup": 900}}},
            {"pve_archive_inventory": {"rows_by_content": {"backup": True}}},
            {},
        )
        for candidate, expected in zip(inventories, (
            [],
            ["PVE storage backups: candidate served 840 rows from a shared archive with 900 backup rows."],
            ["PVE storage backups: candidate has no positive shared-archive backup count to verify its readback."],
            ["PVE storage backups: candidate has no positive shared-archive backup count to verify its readback."],
        ), strict=True):
            with self.subTest(candidate=candidate):
                self.assertEqual(summary.pve_archive_readback_limits(inventories[0], candidate, 840), expected)

    def test_incomplete_proxmox_measurement_keeps_traffic_without_an_rss_verdict(self):
        baseline = {
            "pve_nodes": 3, "guests": 35, "pbs_instances": 2, "total_pbs_snapshots": 5200,
            "snapshots_per_group": 50, "pve_requests": 914, "pbs_requests": 210,
            "sampling_end_reached": True,
            "dashboard": {"connects": 1, "messages": 60, "bytes": 1024, "state_updates": 59},
            "pve_archive_inventory": archive_stats(),
            "pbs_steady_snapshot_group_coverage": {"window_s": 300, "datastores": {
                "pbs1": {"store-archive": {"served_groups": 17, "expected_groups": 17}},
            }},
        }
        undercovered = {
            **baseline, "pve_requests": 900, "pbs_requests": 60,
            "pbs_steady_snapshot_group_coverage": {"window_s": 300, "datastores": {
                "pbs1": {"store-archive": {"served_groups": 0, "expected_groups": 17}},
            }},
        }
        ended_early = {
            **undercovered, "sampling_end_reached": False, "pve_requests": 25, "pbs_requests": 0,
            "pbs_steady_snapshot_group_coverage": None,
        }
        for candidate, end_row, store_row in (
            (undercovered, "yes | yes", "17/17 | 0/17"),
            (ended_early, "yes | no", "17/17 | n/a"),
            (None, "yes | n/a", "17/17 | n/a"),
        ):
            with self.subTest(candidate=end_row):
                code, result, text = self.run_summary(
                    samples(131072, 25, 0), samples(98304, 25, 0, end=900 if candidate is undercovered else 645),
                    estate="proxmox", proxmox={"baseline": baseline, **({"candidate": candidate} if candidate else {})},
                    env={"PULSE_MEMORY_GATE": "0"}, wait_statuses=(0, 1),
                    child_wait_statuses={"candidate": {"driver_wait_status": 1}},
                )
                self.assertEqual(code, 1)
                self.assertEqual(result["status"], "incomplete")
                self.assertEqual(result["failed_runs"]["candidate"], {"worker_wait_status": 1, "driver_wait_status": 1})
                self.assertNotIn("rss_growth_kib", result)
                self.assertNotIn("proxmox_comparison_limits", result)
                self.assertNotIn("Steady-state process RSS observation", text)
                self.assertEqual(result["baseline_proxmox"], baseline)
                self.assertEqual(result["candidate_proxmox"], candidate)
                self.assertIn("Traffic observations only", text)
                self.assertIn(f"| Reached end of planned sampling | {end_row} |", text)
                self.assertIn(f"| pbs1/store-archive | {store_row} |", text)
                self.assertNotIn("RSS change alone", text)

    def test_steady_proxmox_sighting_gap_is_reported_separately_from_the_rss_result(self):
        baseline = {
            "pve_nodes": 3, "guests": 35, "pbs_instances": 2, "total_pbs_snapshots": 5200,
            "snapshots_per_group": 50, "pve_requests": 914, "pbs_requests": 210,
            "pve_guests_recent": 35, "pve_guest_freshness_window_s": 60,
            "dashboard": {"connects": 1, "messages": 60, "bytes": 1024},
            "pve_steady_poll_sightings": {
                "guests_with_sightings": 35, "guests_over_limit": [], "limit_s": 60,
                "longest_gap_ms": 10000, "window_s": 300,
            },
        }
        candidate = dict(baseline, pve_steady_poll_sightings={
            **baseline["pve_steady_poll_sightings"],
            "guests_over_limit": ["lxc/ct-101"], "longest_gap_ms": 150000,
        })
        code, result, text = self.run_summary(
            samples(131072, 25, 0), samples(98304, 25, 0), estate="proxmox",
            proxmox={"baseline": baseline, "candidate": candidate},
            env={"PULSE_MEMORY_GATE": "0"}, wait_statuses=(0, 0),
        )
        self.assertEqual(code, 0)
        self.assertEqual(result["status"], "measured")
        self.assertEqual(result["rss_growth_kib"], -32768)
        self.assertIn("resident memory changed -32.0 MiB (-25.0%)", text)
        self.assertIn("Candidate: PVE guest sightings were missing or exceeded the 60 s gap limit.", text)
        self.assertIn("This RSS change does not establish memory use under equivalent polling.", text)
        self.assertNotIn("No steady-state RSS regression", text)
        self.assertIn("| PVE guests with recent poll sightings at measurement end | 35/35 (last 60 s) |"
                      " 35/35 (last 60 s) |", text)
        self.assertIn("| PVE guest poll sightings during steady RSS sampling |"
                      " 35/35 sighted; 0 with a gap over 60 s; longest 10 s in 300 s |"
                      " 35/35 sighted; 1 with a gap over 60 s; longest 150 s in 300 s |", text)
        self.assertIn("a gap does not identify where observation stopped", text)

    def test_stalled_memory_alert_evaluation_limits_the_proxmox_comparison(self):
        evaluated = {"window_s": 300, "limit_s": 60, "evaluations": 59, "distinct_values": 3, "alerts": 1,
                     "longest_gap_ms": 5000, "complete": True}
        baseline = {
            "pve_nodes": 3, "guests": 35, "pbs_instances": 0, "total_pbs_snapshots": 0,
            "snapshots_per_group": 50, "pve_requests": 914, "pbs_requests": 0,
            "dashboard": {"connects": 1, "messages": 60, "bytes": 1024},
            "pve_steady_poll_sightings": {
                "guests_with_sightings": 35, "guests_over_limit": [], "limit_s": 60,
                "longest_gap_ms": 10000, "window_s": 300,
            },
            "pve_archive_inventory": archive_stats(),
            "alert_canary": "lxc/ct-107",
            "alert_steady_evaluations": evaluated,
        }
        candidate = dict(baseline, alert_steady_evaluations=dict(
            evaluated, evaluations=1, distinct_values=1, longest_gap_ms=280000, complete=False,
        ))
        full = samples(131072, 25, 0)
        code, result, text = self.run_summary(
            full, full, estate="proxmox", proxmox={"baseline": baseline, "candidate": candidate},
            env={"PULSE_MEMORY_GATE": "0"}, wait_statuses=(0, 0),
        )
        self.assertEqual(code, 0)
        self.assertEqual(result["proxmox_comparison_limits"]["steady_polling"], [
            "Candidate: The open memory alert for lxc/ct-107 was not re-evaluated with changing values "
            "within 60 s throughout the RSS window.",
        ])
        self.assertIn("| Open memory alert evaluations during steady RSS sampling |"
                      " 59 for lxc/ct-107 (distinct values: 3); longest gap 5 s in 300 s |"
                      " 1 for lxc/ct-107 (distinct values: 1); longest gap 280 s in 300 s |", text)
        self.assertIn("This RSS change does not establish memory use under equivalent polling.", text)

        missing = dict(baseline, alert_steady_evaluations=None)
        _, missing_result, _ = self.run_summary(
            full, full, estate="proxmox", proxmox={"baseline": missing, "candidate": baseline},
            env={"PULSE_MEMORY_GATE": "0"}, wait_statuses=(0, 0),
        )
        self.assertEqual(missing_result["proxmox_comparison_limits"]["steady_polling"], [
            "Baseline: Memory alert evaluation evidence is unavailable for the RSS window.",
        ])
        _, intact_result, _ = self.run_summary(
            full, full, estate="proxmox", proxmox={"baseline": baseline, "candidate": baseline},
            env={"PULSE_MEMORY_GATE": "0"}, wait_statuses=(0, 0),
        )
        self.assertEqual(intact_result["proxmox_comparison_limits"]["steady_polling"], [])

    def mixed_fixture(self):
        agents = {
            "agents": 30, "docker_agents": 6, "containers_per_docker_agent": 40, "interval_s": 30,
            "accepted": {"host": 900, "docker": 180}, "failed": {"host": 0, "docker": 0},
            "dashboard": {"connects": 1, "messages": 452, "bytes": 3 * 1024 * 1024,
                          "state_messages": 450, "state_updates": 449},
        }
        proxmox = {
            "pve_nodes": 3, "guests": 35, "pbs_instances": 2, "total_pbs_snapshots": 5200,
            "snapshots_per_group": 50, "pve_requests": 914, "pbs_requests": 210,
            "dashboard": {"connects": 1, "messages": 60, "bytes": 1024},
            "pve_steady_poll_sightings": {
                "guests_with_sightings": 35, "guests_over_limit": [], "limit_s": 60,
                "longest_gap_ms": 10000, "window_s": 300,
            },
            "alert_canary": "lxc/ct-107",
            "alert_steady_evaluations": {"window_s": 300, "limit_s": 60, "evaluations": 59, "distinct_values": 3,
                                         "alerts": 1, "longest_gap_ms": 5000, "complete": True},
        }
        return agents, proxmox

    def test_mixed_estate_reports_both_drivers_and_does_not_gate(self):
        agents, proxmox = self.mixed_fixture()
        code, result, text = self.run_summary(
            samples(130000, 25, 0), samples(170000, 25, 0), estate="mixed",
            agents={"baseline": agents, "candidate": agents},
            proxmox={"baseline": proxmox, "candidate": proxmox}, wait_statuses=(0, 0),
            profiles={"collected-inuse_space.txt": "live fixture"}, env={"PULSE_MEMORY_GATE": "0"},
        )
        # Growth past both thresholds is an observation, as in the Proxmox
        # estate; the watch runs it ungated until its noise is known.
        self.assertEqual(code, 0)
        self.assertEqual(result["status"], "measured")
        self.assertTrue(result["exceeded"])
        self.assertFalse(result["regressed"])
        self.assertEqual(result["estate"], "mixed")
        self.assertEqual(result["baseline_agents"], agents)
        self.assertEqual(result["candidate_proxmox"], proxmox)
        self.assertIn("(mixed estate)", text)
        self.assertIn(summary.ESTATES["mixed"], text)
        self.assertIn("**Steady-state process RSS observation:**", text)
        self.assertIn("Reported only: this estate does not gate.", text)
        self.assertNotIn("Steady-state RSS regression", text)
        self.assertIn("| Host reports accepted | 900 | 900 |", text)
        self.assertIn("| Open memory alert evaluations during steady RSS sampling |", text)
        self.assertIn("Surviving bytes:\n\n```\nlive fixture", text)
        # Each driver's own limits stay attached to the one RSS observation.
        self.assertIn("Host state-advance counts are unavailable", "\n".join(result["agent_comparison_limits"]))
        self.assertEqual(set(result["proxmox_comparison_limits"]), {
            "steady_polling", "steady_pbs_snapshot_listings", "post_sample_backups_inventory",
            "steady_pbs_applied_status",
        })
        self.assertEqual(result["proxmox_comparison_limits"]["steady_polling"],
                         summary.proxmox_polling_limits("Baseline", proxmox, 300)
                         + summary.proxmox_polling_limits("Candidate", proxmox, 300)
                         + summary.paired_polling_limits(proxmox, proxmox, 300))
        self.assertNotIn("Mock mode keeps", text)

    def test_incomplete_mixed_measurement_keeps_both_drivers_traffic(self):
        agents, proxmox = self.mixed_fixture()
        code, result, text = self.run_summary(
            samples(130000, 25, 0), samples(98304, 25, 0), estate="mixed",
            agents={"baseline": agents, "candidate": agents}, proxmox={"baseline": proxmox},
            env={"PULSE_MEMORY_GATE": "0"}, wait_statuses=(0, 1),
            child_wait_statuses={"candidate": {"driver_wait_status": 1}},
        )
        self.assertEqual(code, 1)
        self.assertEqual(result["status"], "incomplete")
        self.assertNotIn("rss_growth_kib", result)
        self.assertNotIn("proxmox_comparison_limits", result)
        self.assertEqual(result["candidate_agents"], agents)
        self.assertEqual(result["baseline_proxmox"], proxmox)
        self.assertIsNone(result["candidate_proxmox"])
        self.assertIn("agent_comparison_limits", result)
        self.assertIn("Candidate run did not complete successfully", text)
        self.assertIn("### Agent traffic", text)
        self.assertIn("Traffic observations only", text)
        self.assertNotIn("Steady-state process RSS observation", text)

    def test_steady_pbs_datastore_gap_is_visible_even_when_snapshot_coverage_matches(self):
        primary = {"store-fast": {"responses": 10, "longest_gap_ms": 30000, "applied_used_values": 10, "longest_applied_gap_ms": 40000},
                   "store-archive": {"responses": 10, "longest_gap_ms": 31000, "applied_used_values": 10, "longest_applied_gap_ms": 40000}}
        baseline = {
            "pve_nodes": 3, "guests": 35, "pbs_instances": 2, "total_pbs_snapshots": 5200,
            "snapshots_per_group": 50, "pve_requests": 914, "pbs_requests": 210,
            "dashboard": {"connects": 1, "messages": 60, "bytes": 1024},
            "pve_steady_poll_sightings": {
                "guests_with_sightings": 35, "guests_over_limit": [], "limit_s": 60,
                "longest_gap_ms": 10000, "window_s": 300,
            },
            "pbs_snapshot_group_coverage": {
                name: {"store-fast": {"served_groups": 35, "expected_groups": 35},
                       "store-archive": {"served_groups": 17, "expected_groups": 17}}
                for name in ("pbs1", "pbs2")
            },
            "pbs_steady_datastore_status": {
                "window_s": 300, "datastores": {"pbs1": primary, "pbs2": primary},
            },
            "pve_archive_inventory": archive_stats(),
        }
        candidate = dict(baseline, pbs_steady_datastore_status={
            "window_s": 300,
            "datastores": {
                "pbs1": primary,
                "pbs2": {**primary, "store-archive": {"responses": 0, "longest_gap_ms": 300000, "applied_used_values": 0}},
            },
        })
        full = samples(131072, 25, 0)
        code, result, text = self.run_summary(
            full, full, estate="proxmox", proxmox={"baseline": baseline, "candidate": candidate},
            env={"PULSE_MEMORY_GATE": "0"}, wait_statuses=(0, 0),
        )
        self.assertEqual(code, 0)
        self.assertEqual(result["status"], "measured")
        self.assertIn("Candidate: 1 of 4 PBS datastores had no status response in the RSS window.", text)
        self.assertEqual(result["proxmox_comparison_limits"]["steady_polling"], [
            "Candidate: 1 of 4 PBS datastores had no status response in the RSS window.",
            "PBS datastore status response counts differ between builds. "
            "A count difference alone is not a poll failure.",
        ])
        self.assertNotIn("- Baseline:", text)
        self.assertNotIn("No steady-state RSS regression", text)
        self.assertIn("| PBS snapshot groups served/configured (whole run) | 104/104 | 104/104 |", text)
        self.assertIn("| PBS datastore status responses during steady RSS sampling |"
                      " 4/4 with a response; longest gap 31 s in 300 s |"
                      " 3/4 with a response; longest gap 300 s in 300 s |", text)
        self.assertIn("not proof of backup reads or of Pulse accepting the response", text)

        _, intact_result, intact = self.run_summary(
            full, full, estate="proxmox", proxmox={"baseline": baseline, "candidate": baseline},
            env={"PULSE_MEMORY_GATE": "0"}, wait_statuses=(0, 0),
        )
        self.assertNotIn("Polling evidence limits the comparison", intact)
        self.assertEqual(intact_result["proxmox_comparison_limits"]["steady_polling"], [])
        self.assertIn("Steady-state process RSS observation", intact)
        self.assertNotIn("No steady-state RSS regression", intact)
        self.assertEqual(intact_result["proxmox_comparison_limits"]["steady_pbs_applied_status"], [])

        not_applied = dict(baseline, pbs_steady_datastore_status={
            "window_s": 300, "datastores": {
                "pbs1": primary,
                "pbs2": {**primary, "store-archive": {**primary["store-archive"], "applied_used_values": 1}},
            },
        })
        rc, observed, missing = self.run_summary(
            full, samples(100000, 25, 0), estate="proxmox",
            proxmox={"baseline": baseline, "candidate": not_applied},
            env={"PULSE_MEMORY_GATE": "0"}, wait_statuses=(0, 0),
        )
        self.assertEqual(rc, 0)
        self.assertEqual(observed["proxmox_comparison_limits"]["steady_polling"], [])
        self.assertEqual(observed["proxmox_comparison_limits"]["steady_pbs_applied_status"], [
            "Candidate: fewer than two applied PBS usage values for pbs2/store-archive (1).",
            "Applied PBS usage value counts differ by datastore. A difference alone is not a poll failure.",
        ])
        self.assertIn("| pbs2/store-archive | 10 | 1 |", missing)
        self.assertIn("Applied PBS status evidence limits the comparison.", missing)
        self.assertEqual(observed["rss_growth_kib"], 100000 - 131072)

        silent_candidate = dict(baseline, pbs_steady_datastore_status={
            "window_s": 300, "datastores": {
                "pbs1": primary,
                "pbs2": {**primary, "store-archive": {
                    **primary["store-archive"], "longest_applied_gap_ms": 180000,
                }},
            },
        })
        rc, observed, report = self.run_summary(
            full, samples(100000, 25, 0), estate="proxmox",
            proxmox={"baseline": baseline, "candidate": silent_candidate},
            env={"PULSE_MEMORY_GATE": "0"}, wait_statuses=(0, 0),
        )
        self.assertEqual(rc, 0)
        self.assertEqual(observed["proxmox_comparison_limits"]["steady_polling"], [])
        warning = ("Candidate: no advancing applied PBS usage for pbs2/store-archive for "
                   "180 s, more than half of the 300 s RSS window.")
        self.assertEqual(observed["proxmox_comparison_limits"]["steady_pbs_applied_status"], [warning])
        self.assertIn(warning, report)

        legacy = {key: value for key, value in primary["store-archive"].items()
                  if key != "longest_applied_gap_ms"}
        silent_candidate["pbs_steady_datastore_status"]["datastores"]["pbs2"]["store-archive"] = legacy
        _, observed, _ = self.run_summary(
            full, full, estate="proxmox", proxmox={"baseline": baseline, "candidate": silent_candidate},
            env={"PULSE_MEMORY_GATE": "0"}, wait_statuses=(0, 0),
        )
        self.assertEqual(observed["proxmox_comparison_limits"]["steady_pbs_applied_status"], [
            "Candidate: applied PBS usage timing is unavailable for pbs2/store-archive.",
        ])

        older_window = dict(baseline, pbs_steady_datastore_status={
            **candidate["pbs_steady_datastore_status"], "window_s": 299,
        })
        _, _, mismatched = self.run_summary(
            full, full, estate="proxmox", proxmox={"baseline": older_window, "candidate": baseline},
            env={"PULSE_MEMORY_GATE": "0"}, wait_statuses=(0, 0),
        )
        self.assertIn("Baseline: PBS datastore status evidence is unavailable for the RSS window.", mismatched)
        self.assertNotIn("- Candidate:", mismatched)
        self.assertNotIn("PBS datastores had no status response in the RSS window.", mismatched)
        self.assertIn("| pbs2/store-archive | n/a | 10 | n/a | 31 s |", mismatched)
        self.assertNotIn("PBS datastore status response counts differ", mismatched)

        # Hosted run 46812705861: both sides covered all four stores, but the
        # status traffic differed even though the longest gaps were similar.
        def status_counts(count, gap_ms):
            return dict(baseline, pbs_steady_datastore_status={
                "window_s": 300,
                "datastores": {
                    instance: {store: {"responses": count, "longest_gap_ms": gap_ms}
                               for store in primary}
                    for instance in ("pbs1", "pbs2")
                },
            })

        code, result, unequal = self.run_summary(
            full, samples(98304, 25, 0), estate="proxmox",
            proxmox={"baseline": status_counts(6, 60901), "candidate": status_counts(5, 60877)},
            env={"PULSE_MEMORY_GATE": "0"}, wait_statuses=(0, 0),
        )
        self.assertEqual(code, 0)
        self.assertEqual(result["rss_growth_kib"], -32768)
        self.assertIn("| pbs2/store-archive | 6 | 5 | 60.901 s | 60.877 s |", unequal)
        self.assertIn("PBS datastore status response counts differ", unequal)
        self.assertIn("not a poll failure", unequal)
        self.assertEqual(result["proxmox_comparison_limits"]["steady_polling"], [
            "PBS datastore status response counts differ between builds. "
            "A count difference alone is not a poll failure.",
        ])
        different_store = dict(baseline, pbs_steady_datastore_status={
            "window_s": 300, "datastores": {"pbs1": primary, "pbs3": primary},
        })
        _, result, mismatched_stores = self.run_summary(
            full, full, estate="proxmox", proxmox={"baseline": baseline, "candidate": different_store},
            env={"PULSE_MEMORY_GATE": "0"},
        )
        store_limit = "PBS datastore status evidence covers different datastores in the RSS window."
        self.assertEqual(result["proxmox_comparison_limits"]["steady_polling"], [store_limit])
        self.assertIn(store_limit, mismatched_stores)
        self.assertIn("| pbs2/store-archive | 10 | 10 | 31 s | 31 s |", intact)
        self.assertNotIn("PBS datastore status response counts differ", intact)

        # A completed reply near the end, or bursts on either side of a long
        # gap, can coexist with lower RSS and complete snapshot group coverage.
        for side, count, gap_ms, warning in (
            ("candidate", 1, 150000, "had only one status response in the RSS window (longest gap 150 s)."),
            ("baseline", 6, 150001, "had no status response for 150.001 s, more than half of the 300 s RSS window."),
            ("candidate", 10, 150000, None),
            ("candidate", 10, 60911, None),
        ):
            with self.subTest(side=side, count=count, gap_ms=gap_ms):
                gap = {"responses": count, "longest_gap_ms": gap_ms}
                changed = dict(baseline, pbs_steady_datastore_status={
                    "window_s": 300,
                    "datastores": {"pbs1": primary, "pbs2": {**primary, "store-archive": gap}},
                })
                stats = {"baseline": baseline, "candidate": baseline} | {side: changed}
                code, result, text = self.run_summary(
                    full, samples(98304, 25, 0), estate="proxmox", proxmox=stats,
                    env={"PULSE_MEMORY_GATE": "0"}, wait_statuses=(0, 0),
                )
                self.assertEqual(code, 0)
                self.assertEqual(result["status"], "measured")
                self.assertEqual(result["rss_growth_kib"], -32768)
                self.assertEqual(result[f"{side}_proxmox"], changed)
                self.assertIn("| PBS snapshot groups served/configured (whole run) | 104/104 | 104/104 |", text)
                self.assertIn("4/4 with a response", text)
                if warning:
                    self.assertIn(f"{side.title()}: PBS datastore pbs2/store-archive {warning}", text)
                    self.assertIn("This RSS change does not establish memory use under equivalent polling.", text)
                    self.assertNotIn("datastores had no status response in the RSS window.", text)
                else:
                    self.assertNotIn("Polling evidence limits the comparison", text)

    def test_archive_polling_limits_keep_rss_visible_and_do_not_grant_coverage_for_warmup(self):
        baseline = {
            "pve_nodes": 1, "guests": 35, "pbs_instances": 0, "total_pbs_snapshots": 0,
            "snapshots_per_group": 50, "pve_requests": 914, "pbs_requests": 0,
            "dashboard": {"connects": 1, "messages": 60, "bytes": 1024},
            "pve_steady_poll_sightings": {
                "guests_with_sightings": 35, "guests_over_limit": [], "limit_s": 60,
                "longest_gap_ms": 10000, "window_s": 300,
            },
            "pve_archive_inventory": archive_stats(),
        }

        def compare(candidate):
            return self.run_summary(
                samples(131072, 25, 0), samples(98304, 25, 0), estate="proxmox",
                proxmox={"baseline": baseline, "candidate": candidate},
                env={"PULSE_MEMORY_GATE": "0"}, wait_statuses=(0, 0),
            )

        warmup_only = {
            **archive_stats(), "nodes": {"pve1": {"responses": 10, "steady_responses": 0}},
        }
        code, result, text = compare(dict(baseline, pve_archive_inventory=warmup_only))
        self.assertEqual(code, 0)
        self.assertEqual(result["status"], "measured")
        self.assertEqual(result["rss_growth_kib"], -32768)
        self.assertEqual(result["candidate_proxmox"]["pve_archive_inventory"], warmup_only)
        self.assertIn("Candidate: PVE archive inventory had no completed full response in the RSS window on pve1.", text)
        self.assertIn("This RSS change does not establish memory use under equivalent polling.", text)
        self.assertIn("| PVE archive entries per response | 840 backups, 24 ISOs, 24 templates (144000 bytes) |", text)
        self.assertIn("| PVE archive responses by node (all / steady) | pve1 10/6 | pve1 10/0 |", text)
        self.assertIn("not proof that Pulse accepted or retained those archive rows", text)

        for unavailable in (None, archive_stats(None), archive_stats(299)):
            with self.subTest(archive=unavailable):
                _, _, text = compare(dict(baseline, pve_archive_inventory=unavailable))
                self.assertIn("Candidate: PVE archive response evidence is unavailable for the RSS window.", text)

        _, result, text = compare(dict(baseline, pve_archive_inventory={**archive_stats(), "body_sha256": "d" * 64}))
        self.assertIn("The two PVE archive fixtures were configured with different response bodies.", text)
        self.assertEqual(result["proxmox_comparison_limits"]["steady_polling"], [
            "The two PVE archive fixtures were configured with different response bodies.",
        ])
        for node, count, limit in (
            ("pve1", 5, "PVE archive response counts differ by node in the RSS window."),
            ("pve2", 6, "PVE archive response evidence covers different nodes in the RSS window."),
        ):
            with self.subTest(node=node, count=count):
                changed = {**archive_stats(), "nodes": {node: {"responses": 10, "steady_responses": count}}}
                code, result, text = compare(dict(baseline, pve_archive_inventory=changed))
                self.assertEqual(code, 0)
                self.assertEqual(result["rss_growth_kib"], -32768)
                self.assertEqual(result["proxmox_comparison_limits"]["steady_polling"], [limit])
                self.assertIn(limit, text)
        _, _, text = compare(baseline)
        self.assertNotIn("Polling evidence limits the comparison", text)

    def test_pbs_warmup_coverage_and_steady_status_do_not_hide_missing_snapshot_listings(self):
        whole_run = {"pbs1": {"store-fast": {"served_groups": 2, "expected_groups": 2},
                              "store-archive": {"served_groups": 1, "expected_groups": 1}}}
        baseline = {
            "pve_nodes": 1, "guests": 2, "pbs_instances": 1, "total_pbs_snapshots": 150,
            "snapshots_per_group": 50, "pve_requests": 90, "pbs_requests": 50,
            "dashboard": {"connects": 1, "messages": 60, "bytes": 1024},
            "pve_steady_poll_sightings": {
                "guests_with_sightings": 2, "guests_over_limit": [], "limit_s": 60,
                "longest_gap_ms": 10000, "window_s": 300,
            },
            "pve_archive_inventory": archive_stats(),
            "pbs_snapshot_group_coverage": whole_run,
            "pbs_steady_snapshot_group_coverage": {"window_s": 300, "datastores": whole_run},
            "pbs_steady_datastore_status": {
                "window_s": 300, "datastores": {"pbs1": {
                    "store-fast": {"responses": 10, "longest_gap_ms": 30000},
                    "store-archive": {"responses": 10, "longest_gap_ms": 30000},
                }},
            },
        }

        def compare(snapshot_window, baseline_window=baseline["pbs_steady_snapshot_group_coverage"]):
            candidate = dict(baseline, pbs_steady_snapshot_group_coverage=snapshot_window)
            return self.run_summary(
                samples(131072, 25, 0), samples(98304, 25, 0), estate="proxmox",
                proxmox={"baseline": dict(baseline, pbs_steady_snapshot_group_coverage=baseline_window),
                         "candidate": candidate},
                env={"PULSE_MEMORY_GATE": "0"}, wait_statuses=(0, 0, *SOURCE_ARGS),
            )

        steady = {"window_s": 300, "datastores": {"pbs1": {
            **whole_run["pbs1"], "store-archive": {"served_groups": 0, "expected_groups": 1},
        }}}
        code, result, text = compare(steady)
        self.assertEqual(code, 0)
        self.assertEqual(result["status"], "measured")
        self.assertEqual(result["rss_growth_kib"], -32768)
        self.assertEqual(result["sources"], {
            "baseline": {"tag": STABLE_TAG, "sha": BASELINE_SHA},
            "candidate": {"sha": CANDIDATE_SHA},
        })
        self.assertEqual(result["candidate_proxmox"]["pbs_steady_snapshot_group_coverage"], steady)
        self.assertIn("| pbs1/store-archive | 1/1 | 0/1 |", text)
        self.assertIn("| PBS snapshot groups served/configured (whole run) | 3/3 | 3/3 |", text)
        self.assertIn("| PBS datastore status responses during steady RSS sampling |"
                      " 2/2 with a response; longest gap 30 s in 300 s |"
                      " 2/2 with a response; longest gap 30 s in 300 s |", text)
        self.assertIn("| pbs1/store-fast | 2/2 | 2/2 |", text)
        self.assertIn("PBS snapshot-listing evidence differs", text)
        self.assertIn("not a backup failure", text)
        limits = result["proxmox_comparison_limits"]
        self.assertEqual(limits["steady_polling"], [])
        self.assertEqual(len(limits["steady_pbs_snapshot_listings"]), 1)
        for limit in limits["steady_pbs_snapshot_listings"]:
            self.assertIn(limit, text.replace("**", ""))

        partial = {"window_s": 300, "datastores": {"pbs1": {"store-fast": whole_run["pbs1"]["store-fast"]}}}
        for unavailable in (None, {**steady, "window_s": 299}, partial):
            with self.subTest(unavailable=unavailable):
                _, result, text = compare(unavailable)
                self.assertIn("| pbs1/store-archive | 1/1 | n/a |", text)
                self.assertIn("PBS snapshot-listing evidence differs", text)
                self.assertEqual(result["proxmox_comparison_limits"]["steady_pbs_snapshot_listings"],
                                 limits["steady_pbs_snapshot_listings"])
        _, result, text = compare(baseline["pbs_steady_snapshot_group_coverage"])
        self.assertNotIn("PBS snapshot-listing evidence differs", text)
        self.assertEqual(result["proxmox_comparison_limits"]["steady_pbs_snapshot_listings"], [])
        _, result, text = compare(None, baseline_window=None)
        no_evidence = "No same-window snapshot-listing evidence is available."
        self.assertIn(no_evidence, text)
        self.assertEqual(result["proxmox_comparison_limits"]["steady_pbs_snapshot_listings"], [no_evidence])

    def test_pbs_snapshot_response_counts_disambiguate_equal_group_coverage(self):
        def traffic(fast_count, archive_count):
            return {
                "pve_nodes": 1, "guests": 2, "pbs_instances": 1, "total_pbs_snapshots": 150,
                "snapshots_per_group": 50, "pve_requests": 90, "pbs_requests": 50,
                "dashboard": {"connects": 1, "messages": 60, "bytes": 1024},
                "pbs_steady_snapshot_group_coverage": {"window_s": 300, "datastores": {"pbs1": {
                    "store-fast": {"expected_groups": 2, "served_groups": 2, "completed_responses": fast_count},
                    "store-archive": {"expected_groups": 1, "served_groups": 0, "completed_responses": archive_count},
                }}},
            }

        full = samples(131072, 25, 0)
        for fast_count, count_cell, differs in ((5, "5", True), (2, "2", False),
                                                  (None, "n/a", False), (1, "n/a", False),
                                                  (True, "n/a", False)):
            with self.subTest(fast_count=fast_count):
                baseline, candidate = traffic(2, 0), traffic(fast_count, 0)
                if fast_count is None:
                    del candidate["pbs_steady_snapshot_group_coverage"]["datastores"]["pbs1"]["store-fast"][
                        "completed_responses"]
                code, result, text = self.run_summary(
                    full, full, estate="proxmox", proxmox={"baseline": baseline, "candidate": candidate},
                    env={"PULSE_MEMORY_GATE": "0"}, wait_statuses=(0, 0),
                )
                self.assertEqual(code, 0)
                self.assertEqual(result["status"], "measured")
                self.assertFalse(result["gated"])
                self.assertEqual(result["candidate_proxmox"], candidate)
                self.assertIn(f"| pbs1/store-fast | 2/2 | 2/2 | 2 | {count_cell} |", text)
                self.assertIn("| pbs1/store-archive | 0/1 | 0/1 | 0 | 0 |", text)
                self.assertNotIn("PBS snapshot-listing evidence differs", text)
                self.assertEqual("PBS completed snapshot response counts differ" in text, differs)
                limits = result["proxmox_comparison_limits"]["steady_pbs_snapshot_listings"]
                self.assertEqual(len(limits), int(differs))
                for limit in limits:
                    self.assertIn(limit, text.replace("**", ""))

    def test_proxmox_unavailable_traffic_does_not_erase_adverse_rss(self):
        code, result, text = self.run_summary(
            samples(131072, 25, 0), samples(174080, 25, 0), estate="proxmox",
            env={"PULSE_MEMORY_GATE": "0"}, wait_statuses=(0, 0),
        )
        self.assertEqual(code, 0)
        self.assertEqual(result["status"], "measured")
        self.assertTrue(result["exceeded"])
        self.assertFalse(result["regressed"])
        self.assertIn("resident memory changed +42.0 MiB (+32.8%), past both 15% and 16 MiB", text)
        self.assertIn("Baseline: PVE/PBS polling evidence is unavailable.", text)
        self.assertIn("Candidate: PVE/PBS polling evidence is unavailable.", text)
        self.assertIn("Reported only: this estate does not gate.", text)

    def test_module_only_candidate_is_named_and_retained(self):
        for build, identical in (("modules-changed", False), ("modules-identical", True)):
            with self.subTest(build=build):
                code, result, text = self.run_summary(
                    samples(131072, 25, 0), samples(131072, 25, 0), estate="agents",
                    env={"PULSE_MEMORY_GATE": "0"}, wait_statuses=(0, 0, *SOURCE_ARGS),
                    profiles={"candidate-build": build + "\n"},
                )
                self.assertEqual(code, 0)
                self.assertEqual(result["candidate_build"], build)
                self.assertEqual(result["sources"]["candidate"], {"sha": CANDIDATE_SHA})
                self.assertIn(f"the `{STABLE_TAG}` source built with the Go module requirements", text)
                self.assertIn(f"from `{CANDIDATE_SHA}`", text)
                self.assertIs("measures run-to-run variation" in text, identical)

        # An incomplete module-only pair still says what the candidate was.
        _, result, text = self.run_summary(
            samples(131072, 25, 0), "", wait_statuses=(0, 1, *SOURCE_ARGS),
            profiles={"candidate-build": "modules-changed\n"},
        )
        self.assertEqual(result["status"], "incomplete")
        self.assertEqual(result["candidate_build"], "modules-changed")
        self.assertIn("Go module requirements", text)

    def test_source_build_output_is_unchanged_and_unknown_build_is_not_guessed(self):
        _, result, text = self.run_summary(samples(131072, 25, 0), samples(131072, 25, 0),
                                           profiles={"candidate-build": "source\n"})
        self.assertNotIn("candidate_build", result)
        self.assertNotIn("Candidate binary", text)
        _, result, text = self.run_summary(samples(131072, 25, 0), samples(131072, 25, 0),
                                           profiles={"candidate-build": "../main\n"})
        self.assertEqual(result["candidate_build"], "unknown")
        self.assertIn("candidate binary is not identified", text)

    def test_modules_build_uses_the_baseline_source_and_copied_candidate_module_files(self):
        for identical in (False, True):
            with self.subTest(identical=identical), tempfile.TemporaryDirectory() as tmp:
                root = Path(tmp)
                stable, main, output = (root / name for name in ("stable", "main", "out"))
                stable.mkdir()
                main.mkdir()
                (stable / "go.mod").write_text("module example\nrequire dep v1.0.0\n")
                (stable / "go.sum").write_text("dep v1.0.0 h1:old\n")
                (main / "go.mod").write_text("module example\nrequire dep v1.0.0\n" if identical
                                             else "module example\nrequire dep v1.1.0\n")
                (main / "go.sum").write_text("dep v1.0.0 h1:old\n" if identical else "dep v1.1.0 h1:new\n")
                originals = {path: path.read_bytes() for path in
                             (stable / "go.mod", stable / "go.sum", main / "go.mod", main / "go.sum")}
                # Record each build, then stop after the candidate build: this
                # checks build inputs, not a measurement.
                shims = r'''go() {
  [[ "$1" == build && "$2" == -o ]] || return 80
  printf '%s|%s\n' "$PWD" "${*:4}" >> "$PULSE_TEST_BUILDS"
  [[ "$3" != */pulse-candidate ]] || return 93
}
export -f go
exec bash "$@"
'''
                builds = root / "builds"
                result = subprocess.run(
                    ["bash", "-c", SOURCE_GIT_SHIM + shims, "memory-fixture",
                     str(ROOT / "scripts/memory/compare_release_memory.sh"),
                     str(stable), str(main), str(output), *SOURCE_ARGS],
                    env={**os.environ, **source_env(), "PULSE_TEST_BUILDS": str(builds),
                         "PULSE_FOOTPRINT_ESTATE": "agents", "PULSE_MEMORY_CANDIDATE_BUILD": "modules"},
                    text=True, capture_output=True, timeout=10,
                )
                self.assertEqual(result.returncode, 93, result.stdout + result.stderr)
                modules = output / "candidate-modules"
                self.assertEqual(builds.read_text().splitlines(), [
                    f"{stable}|./cmd/pulse",
                    f"{stable}|-modfile={modules}/go.mod ./cmd/pulse",
                ])
                self.assertEqual((modules / "go.mod").read_bytes(), originals[main / "go.mod"])
                self.assertEqual((modules / "go.sum").read_bytes(), originals[main / "go.sum"])
                self.assertEqual((output / "candidate-build").read_text(),
                                 "modules-identical\n" if identical else "modules-changed\n")
                for path, data in originals.items():
                    self.assertEqual(path.read_bytes(), data)

    def test_unknown_candidate_build_is_refused_before_any_output(self):
        with tempfile.TemporaryDirectory() as tmp:
            stable, main, output = [Path(tmp) / name for name in ("stable", "main", "out")]
            stable.mkdir()
            main.mkdir()
            result = subprocess.run(
                ["bash", "-c", SOURCE_GIT_SHIM +
                 'go() { echo "unexpected build" >&2; return 92; }; export -f go; exec bash "$@"', "memory-fixture",
                 str(ROOT / "scripts/memory/compare_release_memory.sh"), str(stable), str(main),
                 str(output), *SOURCE_ARGS],
                env={**os.environ, **source_env(), "PULSE_MEMORY_CANDIDATE_BUILD": "vendor"},
                text=True, capture_output=True, timeout=5,
            )
            self.assertEqual(result.returncode, 2, result.stdout + result.stderr)
            self.assertIn("Unknown PULSE_MEMORY_CANDIDATE_BUILD", result.stderr)
            self.assertNotIn("unexpected build", result.stderr)
            self.assertFalse(output.exists())

    def test_mock_estate_is_the_default(self):
        _, result, text = self.run_summary(samples(130000, 25, 0), samples(130000, 25, 0))
        self.assertEqual(result["estate"], "mock")
        self.assertIn("(mock estate)", text)
        self.assertNotIn("Agent traffic", text)

    def test_refuses_rss_verdict_without_a_covered_window_on_both_builds(self):
        full = samples(131072, 25, 0)
        cases = (
            ("candidate", lambda t: t <= 30, "only 0 RSS samples"),
            ("candidate", lambda t: t >= 870, "no RSS sample across 600–870 s"),
            ("candidate", lambda t: not 660 <= t <= 750, "no RSS sample across 645–765 s"),
            ("baseline", lambda t: t <= 855, "no RSS sample across 855–900 s"),
        )
        for label, keep, diagnostic in cases:
            with self.subTest(label=label, diagnostic=diagnostic):
                partial = select_samples(full, keep)
                code, result, text = self.run_summary(
                    partial if label == "baseline" else full,
                    partial if label == "candidate" else full,
                    env={"PULSE_MEMORY_GATE": "0"},
                )
                self.assertEqual(code, 1)
                self.assertEqual(result["status"], "incomplete")
                self.assertEqual(result["sampling"]["window_start_s"], 600)
                self.assertIn(diagnostic, result["sampling"][label]["error"])
                self.assertNotIn("regressed", result)
                self.assertNotIn("rss_growth_kib", result)
                self.assertIn("**Incomplete measurement:**", text)
                self.assertIn(f"{label.capitalize()}: {diagnostic}", text)
                self.assertNotIn("No steady-state RSS regression", text)

    def test_uses_one_planned_window_and_allows_one_missed_nominal_sample(self):
        baseline = samples(131072, 25, 0)
        candidate = select_samples(baseline, lambda t: t not in (600, 750, 900))
        code, result, text = self.run_summary(baseline, candidate, wait_statuses=(0, 0))
        self.assertEqual(code, 0)
        self.assertEqual(result["status"], "measured")
        self.assertEqual(result["sampling"], {
            "duration_s": 900, "interval_s": 15, "window_start_s": 600, "max_gap_s": 30,
            "baseline": {"first_s": 600, "last_s": 900, "count": 21},
            "candidate": {"first_s": 615, "last_s": 885, "count": 18},
        })
        self.assertEqual(result["candidate_activity"]["cpu_pct"], 25.0)
        self.assertIn("planned 600–900 s window", text)
        self.assertNotIn("failed_runs", result)

    def test_complete_sample_windows_do_not_clear_a_failed_load_driver(self):
        full = samples(131072, 25, 0)
        code, result, text = self.run_summary(
            full, full, estate="proxmox", wait_statuses=(0, 1), env={"PULSE_MEMORY_GATE": "0"},
            child_wait_statuses={"candidate": {"pulse_wait_status_before_stop": None, "driver_wait_status": 42}},
        )
        self.assertEqual(code, 1)
        self.assertEqual(result["status"], "incomplete")
        self.assertEqual(result["sampling"]["candidate"], {"first_s": 600, "last_s": 900, "count": 21})
        self.assertEqual(result["failed_runs"], {"candidate": {"worker_wait_status": 1, "driver_wait_status": 42}})
        self.assertNotIn("regressed", result)
        self.assertIn("Candidate run did not complete successfully (worker wait status 1; load driver wait status 42)", text)
        self.assertNotIn("No steady-state RSS regression", text)

    def test_failed_multi_driver_run_names_only_a_known_driver_with_a_driver_status(self):
        full = samples(130000, 25, 0)
        for record, expected in (
            ({"driver_wait_status": 1, "driver": "agents"}, {"driver_wait_status": 1, "driver": "agents"}),
            ({"driver_wait_status": 1, "driver": "shell"}, {"driver_wait_status": 1}),
            ({"pulse_wait_status_before_stop": 2, "driver": "proxmox"}, {"pulse_wait_status_before_stop": 2}),
        ):
            with self.subTest(record=record):
                code, result, text = self.run_summary(
                    full, full, estate="mixed", wait_statuses=(0, 1),
                    child_wait_statuses={"candidate": record},
                )
                self.assertEqual(code, 1)
                self.assertEqual(result["failed_runs"]["candidate"], {"worker_wait_status": 1, **expected})
                if "driver" in expected:
                    self.assertIn("agents load driver wait status 1", text)
                else:
                    self.assertNotIn("shell", text)

    def test_worker_failure_without_child_observation_remains_incomplete(self):
        full = samples(131072, 25, 0)
        code, result, text = self.run_summary(
            full, full, wait_statuses=(143, 1),
            child_wait_statuses={"candidate": {"pulse_wait_status_before_stop": True, "driver_wait_status": 256}},
        )
        self.assertEqual(code, 1)
        self.assertEqual(result["failed_runs"], {
            "baseline": {"worker_wait_status": 143}, "candidate": {"worker_wait_status": 1},
        })
        self.assertIn("worker wait status 143; no child wait status observed", text)

    def test_short_run_uses_its_declared_duration(self):
        short = samples(131072, 25, 0, end=38, interval=2)
        code, result, _ = self.run_summary(short, short, duration=40, interval=2)
        self.assertEqual(code, 0)
        self.assertEqual(result["sampling"]["window_start_s"], 26)
        self.assertEqual(result["sampling"]["candidate"], {"first_s": 26, "last_s": 38, "count": 7})

    def test_duplicate_timestamp_cannot_fill_a_sampling_gap(self):
        baseline = samples(131072, 25, 0)
        head, duplicate, rest = baseline.partition("\n675\t")
        edited = head + duplicate.replace("675", "660") + rest
        code, result, _ = self.run_summary(baseline, edited)
        self.assertEqual(code, 1)
        self.assertEqual(result["status"], "incomplete")
        self.assertIn("timestamps must increase", result["sampling"]["candidate"]["error"])

    def test_missing_mapping_sample_does_not_disable_the_rss_gate(self):
        baseline = samples(130000, 25, 0).replace("\t50000\t", "\t0\t")
        candidate = samples(170000, 25, 0, rss_hwm=lambda _: 180000).replace(
            "600\t170000\t50000\t10000\t20000\t30000", "600\t170000\t\t\t\t", 1
        )
        code, result, text = self.run_summary(baseline, candidate)
        self.assertEqual(code, 1)
        self.assertEqual(result["status"], "measured")
        self.assertTrue(result["regressed"])
        self.assertEqual(result["rss_growth_kib"], 40000)
        self.assertEqual(result["candidate_rss_high_water_kib"], 180000)
        self.assertEqual(result["candidate_activity"]["cpu_pct"], 25.0)
        self.assertEqual(result["baseline"]["go_heap_kib"], 0)
        for key in ("go_heap_kib", "go_other_kib", "anon_other_kib", "file_kib"):
            self.assertIsNone(result["candidate"][key])
        self.assertIn("| Go heap | 0.0 | n/a | n/a |", text)
        self.assertIn("Mapping breakdown is unavailable", text)

    def test_shifted_sample_cannot_establish_a_comparison(self):
        full = samples(130000, 25, 0, rss_hwm=lambda _: 160000)
        shifted = full.replace("600\t130000\t50000\t10000\t20000\t30000", "600\t130000\t", 1)
        code, result, _ = self.run_summary(full, shifted)
        self.assertEqual(code, 1)
        self.assertEqual(result["status"], "incomplete")
        self.assertIn("misaligned", result["sampling"]["candidate"]["error"])
        self.assertNotIn("regressed", result)

    def test_invalid_resident_memory_cannot_establish_a_comparison(self):
        full = samples(130000, 25, 0)
        invalid = full.replace("600\t130000\t", "600\tunknown\t", 1)
        code, result, _ = self.run_summary(full, invalid)
        self.assertEqual(code, 1)
        self.assertEqual(result["status"], "incomplete")
        self.assertIn("invalid resident memory sample", result["sampling"]["candidate"]["error"])
        self.assertNotIn("regressed", result)

    def test_reports_cpu_and_write_rates_over_the_final_third(self):
        # 25 ticks/s at 100 Hz is a quarter of a core; 1 MiB per 64 s is 1350 MiB/day.
        code, result, text = self.run_summary(
            samples(130000, 25, 16384), samples(130000, 50, 32768)
        )
        self.assertEqual(code, 1)
        self.assertAlmostEqual(result["baseline_activity"]["cpu_pct"], 25.0)
        self.assertAlmostEqual(result["candidate_activity"]["cpu_pct"], 50.0)
        self.assertAlmostEqual(result["baseline_activity"]["write_mib_per_day"], 1350.0)
        self.assertAlmostEqual(result["candidate_activity"]["wchar_mib_per_day"], 5400.0)
        self.assertIn("| CPU | % of one core | 25.0 | 50.0 | +25.0 |", text)
        self.assertIn("| Disk writes (write_bytes) | MiB/day | 1350.0 | 2700.0 | +1350.0 |", text)
        self.assertIn("| Bytes passed to write-like calls (wchar) | MiB/day | 2700.0 | 5400.0 | +2700.0 |", text)
        # Double the writes, and 1350 MiB/day more, is past the budget.
        self.assertIn("**Disk write regression:**", text)

    def test_cpu_growth_does_not_fail_the_run(self):
        code, result, _ = self.run_summary(samples(130000, 10, 100), samples(130000, 90, 100))
        self.assertEqual(code, 0)
        self.assertFalse(result["regressed"])

    def test_disk_write_budget_needs_both_limits_and_applies_where_memory_does_not_gate(self):
        mib_per_day = 1048576 / 86400
        # Baseline and candidate MiB/day. The first two are nightly Proxmox readings
        # from 25 and 24 December 2026, the third the noisiest mock night.
        for base, cand, exceeded in ((3273.2, 19044.5, True), (3134.6, 2993.7, False), (1094.2, 1385.5, False),
                                     (100, 1000, False), (7000, 8500, False), (7000, 10600, True)):
            for estate in ("mock", "agents", "proxmox"):
                for gate in ("1", "0"):
                    with self.subTest(base=base, cand=cand, estate=estate, gate=gate):
                        code, result, text = self.run_summary(
                            samples(130000, 25, base * mib_per_day), samples(130000, 25, cand * mib_per_day),
                            estate=estate, env={"PULSE_MEMORY_GATE": "0", "PULSE_WRITE_GATE": gate},
                        )
                        self.assertEqual(result["writes_exceeded"], exceeded)
                        self.assertEqual(result["writes_regressed"], exceeded and gate == "1")
                        self.assertEqual(code, int(exceeded and gate == "1"))
                        self.assertFalse(result["regressed"])
                        self.assertEqual("**Disk write regression:**" in text, exceeded)
                        self.assertEqual("this run does not gate writes" in text, exceeded and gate == "0")

    def test_tiny_negative_change_prints_as_zero(self):
        self.assertEqual(summary.format_change(0.62, 0.6), "+0.0")

    def test_missing_io_accounting_reports_not_available(self):
        code, result, text = self.run_summary(
            samples(130000, 25, 0, io=False), samples(130000, 25, 0, io=False)
        )
        self.assertEqual(code, 0)
        self.assertIsNone(result["candidate_activity"]["write_mib_per_day"])
        self.assertIsNone(result["writes_exceeded"])
        self.assertIn("Disk write budget not checked", text)
        self.assertNotIn("within budget", text)
        self.assertIn("| Disk writes (write_bytes) | MiB/day | n/a | n/a | n/a |", text)

    def test_process_peak_separate_from_unchanged_sampled_rss_and_gate(self):
        code, result, text = self.run_summary(
            samples(131072, 25, 0, rss_hwm=lambda _: 163840),
            samples(131072, 25, 0, rss_hwm=lambda t: 131072 if t == 0 else 262144),
        )
        self.assertEqual(code, 0)
        self.assertEqual(result["rss_growth_kib"], 0)
        self.assertFalse(result["regressed"])
        self.assertEqual(result["baseline_rss_high_water_kib"], 163840)
        self.assertEqual(result["candidate_rss_high_water_kib"], 262144)
        self.assertIn("No steady-state RSS regression", text)
        self.assertIn("| Process RSS high-water mark | 160.0 | 256.0 | +96.0 |", text)
        self.assertIn("does not measure cgroup usage", text)

    def test_incomplete_window_keeps_independent_process_peaks_without_comparing_them(self):
        baseline = samples(131072, 25, 0, rss_hwm=lambda _: 163840)
        candidate = samples(131072, 25, 0, rss_hwm=lambda _: 262144, end=300)
        code, result, text = self.run_summary(baseline, candidate, wait_statuses=(0, 1))

        self.assertEqual(code, 1)
        self.assertEqual(result["status"], "incomplete")
        self.assertEqual(result["process_rss_high_water_observations"], {
            "baseline": {"elapsed_s": 900, "rss_high_water_kib": 163840},
            "candidate": {"elapsed_s": 300, "rss_high_water_kib": 262144},
        })
        self.assertNotIn("rss_growth_kib", result)
        self.assertNotIn("regressed", result)
        self.assertIn("Candidate: 256.0 MiB through its sample at 300 s", text)
        self.assertIn("Do not compare them", text)

    def test_incomplete_window_does_not_backfill_unusable_last_process_peak(self):
        baseline = samples(131072, 25, 0)  # Legacy data without VmHWM.
        for invalid in ("", "0", "-1", "unavailable", "120000", "262144\textra"):
            with self.subTest(invalid=invalid):
                candidate = samples(
                    131072, 25, 0, rss_hwm=lambda t: 262144 if t < 300 else invalid, end=300,
                )
                code, result, text = self.run_summary(baseline, candidate)
                self.assertEqual(code, 1)
                self.assertEqual(result["process_rss_high_water_observations"],
                                 {"baseline": None, "candidate": None})
                self.assertIn("Candidate: unavailable", text)

    def test_legacy_samples_do_not_substitute_current_rss_for_high_water(self):
        code, result, text = self.run_summary(
            samples(131072, 25, 0), samples(131072, 25, 0, rss_hwm=lambda _: 163840)
        )
        self.assertEqual(code, 0)
        self.assertIsNone(result["baseline_rss_high_water_kib"])
        self.assertIn("| Process RSS high-water mark | n/a | 160.0 | n/a |", text)

    def test_missing_or_invalid_last_high_water_keeps_comparison_unknown(self):
        for invalid in ("", "0", "-1", "unavailable"):
            with self.subTest(invalid=invalid):
                code, result, text = self.run_summary(
                    samples(131072, 25, 0, rss_hwm=lambda t: 163840 if t < 900 else invalid),
                    samples(131072, 25, 0, rss_hwm=lambda _: 163840),
                )
                self.assertEqual(code, 0)
                self.assertIsNone(result["baseline_rss_high_water_kib"])
                self.assertIn("| Process RSS high-water mark | n/a | 160.0 | n/a |", text)

    def test_end_peak_accepts_only_plausible_timed_observations(self):
        with tempfile.TemporaryDirectory() as tmp:
            out = Path(tmp)
            boundary = out / "end-peak-baseline.tsv"
            last = {"elapsed_s": 886, "rss_high_water_kib": 170000}
            self.assertIsNone(summary.end_process_peak(out, "baseline", 900, 15, last))
            for row in ("900\t120000\t200000\n", "901\t120000\t200000\n"):
                boundary.write_text(row)
                self.assertEqual(summary.end_process_peak(out, "baseline", 900, 15, last),
                                 {"elapsed_s": int(row[:3]), "rss_high_water_kib": 200000})
            for row in ("899\t120000\t200000\n", "916\t120000\t200000\n",
                        "900\t210000\t200000\n", "900\t120000\t165000\n",
                        "900\t120000\t\n", "900\t120000\t200000\textra\n"):
                with self.subTest(row=row):
                    boundary.write_text(row)
                    self.assertIsNone(summary.end_process_peak(out, "baseline", 900, 15, last))

    def test_memory_regression_still_fails(self):
        code, result, _ = self.run_summary(samples(130000, 25, 0), samples(170000, 25, 0))
        self.assertEqual(code, 1)
        self.assertTrue(result["regressed"])


class ReleaseMemoryLauncherTests(unittest.TestCase):
    def test_finished_load_drivers_stop_sampling_and_keep_their_actual_wait_status(self):
        # Both drivers exit long before the requested window. One exits zero:
        # it is still missing the workload that the RSS window is meant to measure.
        for estate in ("agents", "proxmox", "mixed"):
            with self.subTest(estate=estate), tempfile.TemporaryDirectory() as tmp:
                root = Path(tmp)
                baseline, candidate, output = (root / name for name in ("stable", "main", "out"))
                baseline.mkdir()
                candidate.mkdir()
                shims = r'''go() {
  [[ "$1" == build && "$2" == -o ]] || return 80
  printf '#!/bin/bash\nexec sleep 8\n' > "$3"
  chmod +x "$3"
}
curl() { : > "$PULSE_TEST_OUT/unexpected-profile"; return 80; }
python3() {
  case "$1" in
    */agent_load.py|*/proxmox_load.py)
      if [[ "$label" == baseline ]]; then exit 0; else exit 42; fi ;;
    */read_backups_inventory.py) : > "$PULSE_TEST_OUT/unexpected-inventory"; return 81 ;;
    *) command python3 "$@" ;;
  esac
}
export -f go curl python3
exec bash "$@"
'''
                result = subprocess.run(
                    ["bash", "-c", SOURCE_GIT_SHIM + shims, "memory-fixture",
                     str(ROOT / "scripts/memory/compare_release_memory.sh"),
                     str(baseline), str(candidate), str(output), *SOURCE_ARGS],
                    env={**os.environ, **source_env(), "PULSE_TEST_OUT": str(output),
                         "PULSE_FOOTPRINT_ESTATE": estate,
                         "PULSE_MEMORY_DURATION": "30", "PULSE_MEMORY_INTERVAL": "1"},
                    text=True, capture_output=True, timeout=15,
                )
                self.assertEqual(result.returncode, 1, result.stdout + result.stderr)
                observation = json.loads((output / "result.json").read_text())
                self.assertEqual(observation["status"], "incomplete")
                failed_runs = observation["failed_runs"]
                drivers = ("agents", "proxmox") if estate == "mixed" else (estate,)
                if estate == "mixed":
                    # Either driver may be seen first; the record names it.
                    for side in failed_runs:
                        self.assertIn(failed_runs[side].pop("driver"), drivers)
                self.assertEqual(failed_runs, {
                    side: {"worker_wait_status": 1, "driver_wait_status_before_stop": status}
                    for side, status in (("baseline", 0), ("candidate", 42))
                })
                self.assertNotIn("regressed", observation)
                self.assertFalse((output / "unexpected-profile").exists())
                self.assertFalse((output / "unexpected-inventory").exists())
                for side, status in (("baseline", 0), ("candidate", 42)):
                    self.assertTrue(any(
                        f"{side} {driver} load driver exited before the watch stopped it (wait status {status})"
                        in result.stderr for driver in drivers), result.stderr)
                    self.assertIn(f"load driver wait status before the watch's stop {status}",
                                  (output / "summary.md").read_text())

    def test_mixed_estate_stops_the_remaining_driver_when_its_peer_exits_early(self):
        # The agent driver exits while the Proxmox fixture would keep serving
        # until its own deadline. The run must end now, stop that peer and
        # name the driver that ended the workload.
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            baseline, candidate, output = (root / name for name in ("stable", "main", "out"))
            baseline.mkdir()
            candidate.mkdir()
            shims = r'''go() {
  [[ "$1" == build && "$2" == -o ]] || return 80
  printf '#!/bin/bash\nexec sleep 8\n' > "$3"
  chmod +x "$3"
}
curl() { : > "$PULSE_TEST_OUT/unexpected-profile"; return 80; }
python3() {
  case "$1" in
    */agent_load.py) command sleep 0.3; exit 42 ;;
    */proxmox_load.py)
      trap ': > "$PULSE_TEST_OUT/proxmox-stopped-$label"; exit 0' TERM
      while :; do command sleep 0.05; done ;;
    */read_backups_inventory.py) : > "$PULSE_TEST_OUT/unexpected-inventory"; return 81 ;;
    *) command python3 "$@" ;;
  esac
}
export -f go curl python3
exec bash "$@"
'''
            result = subprocess.run(
                ["bash", "-c", SOURCE_GIT_SHIM + shims, "memory-fixture",
                 str(ROOT / "scripts/memory/compare_release_memory.sh"),
                 str(baseline), str(candidate), str(output), *SOURCE_ARGS],
                env={**os.environ, **source_env(), "PULSE_TEST_OUT": str(output),
                     "PULSE_FOOTPRINT_ESTATE": "mixed",
                     "PULSE_MEMORY_DURATION": "60", "PULSE_MEMORY_INTERVAL": "1"},
                text=True, capture_output=True, timeout=20,
            )
            self.assertEqual(result.returncode, 1, result.stdout + result.stderr)
            observation = json.loads((output / "result.json").read_text())
            self.assertEqual(observation["status"], "incomplete")
            self.assertEqual(observation["failed_runs"], {
                side: {"worker_wait_status": 1, "driver_wait_status_before_stop": 42, "driver": "agents"}
                for side in ("baseline", "candidate")
            })
            self.assertIn("agents load driver wait status before the watch's stop 42",
                          (output / "summary.md").read_text())
            for side in ("baseline", "candidate"):
                self.assertTrue((output / f"proxmox-stopped-{side}").exists())
                self.assertIn(f"{side} agents load driver exited before the watch stopped it (wait status 42)",
                              result.stderr)
                self.assertFalse((output / f"proxmox-backups-{side}.json").exists())
            self.assertFalse((output / "unexpected-profile").exists())
            self.assertFalse((output / "unexpected-inventory").exists())

    def test_existing_output_directory_is_not_reused(self):
        with tempfile.TemporaryDirectory() as tmp:
            stable, main, output = [Path(tmp) / name for name in ("stable", "main", "out")]
            for directory in (stable, main, output):
                directory.mkdir()
            earlier_profile = output / "heap-baseline.pb.gz"
            earlier_profile.write_bytes(b"previous-run-fixture")
            result = subprocess.run(
                ["bash", "-c", SOURCE_GIT_SHIM +
                 'go() { echo "unexpected build" >&2; return 92; }; export -f go; exec bash "$@"', "memory-fixture",
                 str(ROOT / "scripts/memory/compare_release_memory.sh"), str(stable), str(main),
                 str(output), *SOURCE_ARGS],
                env={**os.environ, **source_env(), "PULSE_FOOTPRINT_ESTATE": "mock"},
                text=True, capture_output=True, timeout=5,
            )
            self.assertEqual(result.returncode, 2, result.stdout + result.stderr)
            self.assertIn("new output directory", result.stderr)
            self.assertNotIn("unexpected build", result.stderr)
            self.assertEqual(list(output.iterdir()), [earlier_profile])
            self.assertEqual(earlier_profile.read_bytes(), b"previous-run-fixture")
            self.assertEqual(list(stable.iterdir()), [])
            self.assertEqual(list(main.iterdir()), [])

    def test_invalid_mismatched_or_dirty_source_never_creates_build_inputs(self):
        for args, dirty_source, message in (
            (SOURCE_ARGS[:1], "", "Usage:"),
            (("v6.8.0-rc.1", BASELINE_SHA, CANDIDATE_SHA), "", "Invalid stable tag"),
            ((STABLE_TAG, "c" * 40, CANDIDATE_SHA), "", "baseline checkout"),
            ((STABLE_TAG, BASELINE_SHA, "c" * 40), "", "candidate checkout"),
            (SOURCE_ARGS, "stable", "baseline checkout is changed"),
            (SOURCE_ARGS, "main", "candidate checkout is changed"),
        ):
            with self.subTest(args=args, dirty_source=dirty_source), tempfile.TemporaryDirectory() as tmp:
                stable, main, output = [Path(tmp) / name for name in ("stable", "main", "out")]
                stable.mkdir()
                main.mkdir()
                result = subprocess.run(
                    ["bash", "-c", SOURCE_GIT_SHIM + 'exec bash "$@"', "memory-fixture",
                     str(ROOT / "scripts/memory/compare_release_memory.sh"), str(stable), str(main),
                     str(output), *args],
                    env={**os.environ, **source_env(), "PULSE_TEST_DIRTY_SOURCE": dirty_source},
                    text=True, capture_output=True, timeout=5,
                )
                self.assertEqual(result.returncode, 2, result.stdout + result.stderr)
                self.assertIn(message, result.stderr)
                self.assertFalse(output.exists())
                self.assertEqual(list(stable.iterdir()), [])
                self.assertEqual(list(main.iterdir()), [])

    def test_launch_parity_and_incomplete_report_after_early_pulse_exit(self):
        # Exercise the actual Bash launch, not a copy of its env arguments.
        # The fixture records its environment and deliberately exits, so this
        # exercises launcher reporting, not a real server, bind or RSS verdict.
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            baseline, candidate, output = [root / name for name in ("stable", "main", "out")]
            tool_bin = root / "bin"
            for directory in (baseline, candidate, tool_bin):
                directory.mkdir()
            fixture = root / "pulse-fixture"
            fixture.write_text(
                '#!/bin/bash\nset -eu\n'
                'printf "%s:%s\\n" "${PULSE_METRICS_BIND_ADDRESS-unset}" '
                '"${PULSE_METRICS_PORT-unset}" > "$PULSE_DATA_DIR/metrics-bind"\n'
                'case "$PULSE_DATA_DIR" in */data-candidate) exit 42 ;; *) exit 0 ;; esac\n'
            )
            fixture.chmod(0o700)
            for name, body in (
                ("go", 'set -eu\n[[ "$1" == build && "$2" == -o ]]\ncp "$PULSE_TEST_BINARY" "$3"\n'),
                ("curl", "exit 1\n"),
            ):
                fake = tool_bin / name
                fake.write_text("#!/bin/bash\n" + body)
                fake.chmod(0o700)
            result = subprocess.run(
                ["bash", str(ROOT / "scripts/memory/compare_release_memory.sh"),
                 str(baseline), str(candidate), str(output)],
                env={**os.environ, "PATH": f"{tool_bin}:{os.environ['PATH']}",
                     "PULSE_TEST_BINARY": str(fixture), "PULSE_FOOTPRINT_ESTATE": "mock",
                     "PULSE_MEMORY_DURATION": "8", "PULSE_MEMORY_INTERVAL": "1"},
                text=True, capture_output=True, timeout=30,
            )
            self.assertEqual(result.returncode, 1, result.stdout + result.stderr)
            for label in ("baseline", "candidate"):
                with self.subTest(label=label):
                    self.assertEqual((output / f"data-{label}" / "metrics-bind").read_text(),
                                     "127.0.0.1:0\n")
            observation = json.loads((output / "result.json").read_text())
            self.assertEqual(observation["status"], "incomplete")
            self.assertNotIn("sources", observation)  # Legacy local invocation is not source-bound.
            self.assertEqual(observation["failed_runs"], {
                "baseline": {"worker_wait_status": 1, "pulse_wait_status_before_stop": 0},
                "candidate": {"worker_wait_status": 1, "pulse_wait_status_before_stop": 42},
            })
            summary_text = (output / "summary.md").read_text()
            for label, status in (("Baseline", 0), ("Candidate", 42)):
                self.assertIn(f"{label.lower()} exited before the watch stopped it (wait status {status})", result.stderr)
                self.assertIn(f"{label} run did not complete successfully", summary_text)
                self.assertIn(f"Pulse wait status before the watch's stop {status}", summary_text)
            self.assertNotIn("regressed", observation)
            self.assertNotIn("No steady-state RSS regression", summary_text)

    def test_full_window_requires_normal_stop_but_not_optional_mapping_data(self):
        for mode, expected, failure_field in (
            ("exit-during-profile", 1, "pulse_wait_status_before_stop"),
            ("unexpected-stop-status", 1, "pulse_wait_status_after_stop_request"),
            ("normal-term", 0, None),
            ("proxmox-driver-fails", 1, "driver_wait_status"),
            ("mixed-normal", 0, None),
            ("mixed-agents-fail", 1, "driver_wait_status"),
            ("unreadable-smaps", 0, None),
            ("empty-smaps", 0, None),
        ):
            estate = ("mixed" if mode.startswith("mixed-") else
                      "proxmox" if mode in ("normal-term", "proxmox-driver-fails") else "mock")
            with self.subTest(mode=mode), tempfile.TemporaryDirectory() as tmp:
                root = Path(tmp)
                baseline, candidate, output = [root / name for name in ("stable", "main", "out")]
                for directory in (baseline, candidate):
                    directory.mkdir()
                (candidate / "mode").write_text(mode)
                smaps = root / "fixture-smaps"
                smaps.write_text(
                    "1000-2000 rw-p 00000000 00:00 0                 [anon: Go: heap]\n"
                    "Rss:                  50000 kB\n"
                    "2000-3000 rw-p 00000000 00:00 0                 [anon: Go: runtime]\n"
                    "Rss:                  10000 kB\n"
                    "3000-4000 rw-p 00000000 00:00 0\n"
                    "Rss:                  20000 kB\n"
                    "4000-5000 r-xp 00000000 00:00 1                 /fixture/file\n"
                    "Rss:                  30000 kB\n"
                )
                fixture = root / "pulse-fixture"
                fixture.write_text(
                    '''#!/usr/bin/env python3
import os
from pathlib import Path
import signal

data = Path(os.environ["PULSE_DATA_DIR"])
mode = (data.parent.parent / "main" / "mode").read_text() if data.name == "data-candidate" else "graceful"
signal.alarm(15)  # Do not leave a fixture process behind if the test fails.
signal.signal(signal.SIGUSR1, lambda *_: os._exit(42))
if mode != "normal-term":
    signal.signal(signal.SIGTERM, lambda *_: os._exit(42 if mode == "unexpected-stop-status" else 0))
(data / "ready").touch()
while True:
    signal.pause()
'''
                )
                fixture.chmod(0o700)
                # Control the clock and counters so both sides have a complete
                # window, but exercise the real launch, signals, wait and summary.
                shims = r'''go() {
  [[ "$1" == build && "$2" == -o ]] && cp "$PULSE_TEST_BINARY" "$3"
}
date() {
  # The archive pair fixes one timestamp before either worker starts.
  if [[ -z "${data-}" ]]; then printf '%s\n' 90; return; fi
  local tick=100 i
  for ((i=0; i<100; i++)); do
    [[ -f "$data/ready" ]] && break
    command sleep 0.02
  done
  [[ -f "$data/ready" ]] || return 1
  [[ ! -f "$data/clock" ]] || read -r tick < "$data/clock"
  if [[ "$PULSE_FOOTPRINT_ESTATE" == proxmox || "$PULSE_FOOTPRINT_ESTATE" == mixed ]] && [[ "$tick" == 108 ]]; then
    for ((i=0; i<100; i++)); do
      [[ -f "$data/upstreams-ready" ]] && break
      command sleep 0.02
    done
    [[ -f "$data/upstreams-ready" ]] || return 1
  fi
  printf '%s\n' "$((tick + 1))" > "$data/clock"
  printf '%s\n' "$tick"
}
awk() {
  case "${2-}" in
    /proc/*/status)
      local tick
      read -r tick < "$data/clock"
      if [[ "$tick" == 109 && "$label" == candidate ]]; then
        [[ ! -e "$PULSE_TEST_OUT/profile-$label" && ! -e "$data/inventory-read" ]] || return 2
        printf '131072\t262144\n'
      else
        printf '131072\t163840\n'
      fi
      ;;
    /proc/*/smaps)
      if [[ "$label" == candidate ]]; then
        case "$PULSE_TEST_MODE" in
          unreadable-smaps) printf '123\t456'; return 2 ;;
          empty-smaps) command awk "$1" /dev/null; return $? ;;
        esac
      fi
      command awk "$1" "$PULSE_TEST_SMAPS"
      ;;
    /proc/*/io) printf '1024\t2048' ;;
    *) command awk "$@" ;;
  esac
}
curl() {
  printf '%s\n' "$@" > "$PULSE_TEST_OUT/profile-$label"
  local i
  while (( $# > 1 )); do
    if [[ "$1" == -o ]]; then
      printf 'partial' > "$2"
      break
    fi
    shift
  done
  if [[ "$label" == candidate && "$PULSE_TEST_MODE" == exit-during-profile ]]; then
    kill -USR1 "$pid"
    for ((i=0; i<100; i++)); do
      kill -0 "$pid" 2>/dev/null || break
      command sleep 0.02
    done
  fi
  return 28
}
python3() {
  if [[ "$1" == */agent_load.py ]]; then
    printf '%s\n' "$@" > "$PULSE_TEST_OUT/agents-args-$label"
    trap 'printf "stopped\n" > "$data/agents-stopped"
          [[ "$label:$PULSE_TEST_MODE" != candidate:mixed-agents-fail ]] || exit 42
          exit 0' TERM
    while :; do command sleep 0.02; done
  fi
  if [[ "$1" == */proxmox_load.py ]]; then
    # The poll decoder is tested separately. Here capture the actual
    # launcher's requested observation window under the controlled clock.
    printf '%s\n' "$@" > "$PULSE_TEST_OUT/proxmox-args-$label"
    trap 'printf "stopped\n" > "$data/upstreams-stopped"
          [[ "$label:$PULSE_TEST_MODE" != candidate:proxmox-driver-fails ]] || exit 42
          exit 0' TERM
    : > "$data/upstreams-ready"
    while :; do command sleep 0.02; done
  fi
  if [[ "$1" == */read_backups_inventory.py ]]; then
    local tick
    read -r tick < "$data/clock"
    [[ "$tick" == 109 && -f "$data/upstreams-ready" && -f "$PULSE_TEST_OUT/profile-$label" ]] || return 2
    : > "$data/inventory-read"
    if [[ -f "$data/upstreams-stopped" ]]; then
      printf '{"pbs":{"status":"fixture-stopped-before-readback"}}\n'
    else
      printf '{"pbs":{"status":"observed","rows":2}}\n'
    fi
    return 0
  fi
  command python3 "$@"
}
sleep() { :; }
export -f go date awk curl python3 sleep
exec bash "$@"
'''
                result = subprocess.run(
                    ["bash", "-c", SOURCE_GIT_SHIM + shims, "memory-fixture",
                     str(ROOT / "scripts/memory/compare_release_memory.sh"),
                     str(baseline), str(candidate), str(output), *SOURCE_ARGS],
                    env={**os.environ, **source_env(), "PULSE_TEST_BINARY": str(fixture),
                         "PULSE_TEST_SMAPS": str(smaps),
                         "PULSE_TEST_OUT": str(output), "PULSE_TEST_MODE": mode,
                         "PULSE_FOOTPRINT_ESTATE": estate,
                         "PULSE_MEMORY_GATE": "0", "PULSE_MEMORY_DURATION": "8", "PULSE_MEMORY_INTERVAL": "1"},
                    text=True, capture_output=True, timeout=25,
                )
                self.assertEqual(result.returncode, expected, result.stdout + result.stderr)
                observation = json.loads((output / "result.json").read_text())
                self.assertEqual(observation["sources"], {
                    "baseline": {"tag": STABLE_TAG, "sha": BASELINE_SHA},
                    "candidate": {"sha": CANDIDATE_SHA},
                })
                self.assertIn(f"Baseline: `{STABLE_TAG}` at `{BASELINE_SHA}`. Candidate: `{CANDIDATE_SHA}`.",
                              (output / "summary.md").read_text())
                for side in ("baseline", "candidate"):
                    self.assertEqual(observation["sampling"][side], {"first_s": 5, "last_s": 7, "count": 3})
                self.assertEqual(observation["process_rss_end_observations"], {
                    "baseline": {"elapsed_s": 8, "rss_high_water_kib": 163840},
                    "candidate": {"elapsed_s": 8, "rss_high_water_kib": 262144},
                })
                self.assertIn("256.0 MiB at 8 s", (output / "summary.md").read_text())
                if failure_field is not None:
                    self.assertEqual(observation["status"], "incomplete")
                    named = {"driver": "agents"} if mode == "mixed-agents-fail" else {}
                    self.assertEqual(observation["failed_runs"], {
                        "candidate": {"worker_wait_status": 1, failure_field: 42, **named},
                    })
                    self.assertNotIn("regressed", observation)
                    self.assertEqual(observation["process_rss_high_water_observations"], {
                        side: {"elapsed_s": 7, "rss_high_water_kib": 163840}
                        for side in ("baseline", "candidate")
                    })
                    self.assertIn("load failed (exit 42)" if failure_field == "driver_wait_status"
                                  else "wait status 42", result.stderr)
                    if mode == "mixed-agents-fail":
                        self.assertIn("candidate agents load failed (exit 42)", result.stderr)
                else:
                    self.assertEqual(observation["status"], "measured")
                    self.assertNotIn("failed_runs", observation)
                    if mode.endswith("-smaps"):
                        self.assertEqual(observation["candidate"]["rss_kib"], 131072)
                        self.assertIsNone(observation["candidate"]["go_heap_kib"])
                        self.assertEqual(observation["baseline"]["go_heap_kib"], 50000)
                        self.assertEqual(observation["candidate_rss_high_water_kib"], 163840)
                        self.assertEqual(observation["candidate_activity"]["write_mib_per_day"], 0.0)
                        row = (output / "samples-candidate.tsv").read_text().splitlines()[-1].split("\t")
                        self.assertEqual(row[2:6], [""] * 4)
                        self.assertEqual(row[7:], ["1024", "2048", "163840"])
                for side in ("baseline", "candidate"):
                    collected = output / f"collected-{side}.pb.gz.partial"
                    if estate == "mixed":
                        # Both drivers share the window and the post-sample stop.
                        args = (output / f"agents-args-{side}").read_text().splitlines()
                        self.assertEqual(args[args.index("--steady-since") + 1], "105")
                        self.assertEqual(args[args.index("--sample-until") + 1], "108")
                        self.assertTrue((output / f"data-{side}" / "agents-stopped").exists())
                        agents_failed = mode == "mixed-agents-fail" and side == "candidate"
                        self.assertEqual(collected.exists(), not agents_failed)
                    else:
                        self.assertFalse(collected.exists())
                    if estate != "mock":
                        args = (output / f"proxmox-args-{side}").read_text().splitlines()
                        self.assertEqual(args[args.index("--steady-since") + 1], "105")
                        self.assertEqual(args[args.index("--sample-until") + 1], "108")
                        self.assertEqual(args[args.index("--archive-as-of") + 1], "90")
                        self.assertTrue((output / f"data-{side}" / "upstreams-stopped").exists())
                        self.assertTrue((output / f"data-{side}" / "inventory-read").exists())
                        path = output / f"proxmox-backups-{side}.json"
                        if mode in ("proxmox-driver-fails", "mixed-agents-fail") and side == "candidate":
                            self.assertFalse(path.exists())
                        else:
                            self.assertEqual(json.loads(path.read_text())["pbs"],
                                             {"status": "observed", "rows": 2})
                    args = (output / f"profile-{side}").read_text().splitlines()
                    self.assertIn("--max-time", args)
                    self.assertEqual(args[args.index("--max-time") + 1], "5")
                    self.assertEqual((output / f"heap-{side}.pb.gz.partial").read_text(), "partial")
                    self.assertFalse((output / f"heap-{side}.pb.gz").exists())
                    # The runtime counter read shares the heap profile's bound
                    # and is never kept from a partial download. A Pulse that
                    # exited during the heap profile is not asked for it.
                    memstats = output / f"memstats-{side}.txt.partial"
                    if mode == "exit-during-profile" and side == "candidate":
                        self.assertFalse(memstats.exists())
                    else:
                        self.assertEqual(memstats.read_text(), "partial")
                    self.assertFalse((output / f"memstats-{side}.txt").exists())


if __name__ == "__main__":
    unittest.main()
