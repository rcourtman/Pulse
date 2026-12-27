#!/usr/bin/env python3
"""Exercise PVE guest/archive and PBS snapshot coverage in the memory watch."""

from collections import Counter
from datetime import datetime, timezone
import hashlib
import json
from pathlib import Path
import sys
import threading
import unittest
from unittest.mock import Mock, patch
from urllib.error import HTTPError
from urllib.request import urlopen

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "memory"))
import proxmox_load as load


END = 1_795_305_900  # Synthetic end of RSS sampling, Unix seconds.


class ProxmoxMemoryLoadTests(unittest.TestCase):
    def test_cluster_inventory_matches_estate_and_node_lists(self):
        counters = Counter()
        nodes = ["pve1", "pve2", "pve3"]
        handler, guest_refs, _ = load.make_pve_handler(
            nodes, 6, 5, counters, threading.Lock(),
            archive_as_of=END, steady_since=END - 300, sample_until=END,
        )
        with load.ThreadedHTTPServer(("127.0.0.1", 0), handler) as server:
            worker = threading.Thread(target=server.serve_forever, daemon=True)
            worker.start()
            try:
                def get(path):
                    with urlopen(f"http://127.0.0.1:{server.server_port}/api2/json{path}", timeout=5) as response:
                        self.assertEqual(response.status, 200)
                        return json.load(response)["data"]

                inventory = get("/cluster/resources?type=vm")
                self.assertEqual(Counter(row["type"] for row in inventory), {"qemu": 20, "lxc": 15})
                self.assertEqual(len({row["vmid"] for row in inventory}), 35)
                self.assertEqual(
                    {(row["node"], "vm" if row["type"] == "qemu" else "ct", row["vmid"], row["name"])
                     for row in inventory},
                    set(guest_refs),
                )
                for row in inventory:
                    self.assertEqual(row["id"], f"{row['type']}/{row['vmid']}")
                    self.assertEqual(row["status"], "running")
                    self.assertGreater(row["maxcpu"], 0)
                    self.assertGreater(row["mem"], 0)
                    self.assertGreater(row["diskread"], 0)
                for node in nodes:
                    for kind in ("qemu", "lxc"):
                        self.assertEqual(
                            {row["vmid"] for row in get(f"/nodes/{node}/{kind}")},
                            {r["vmid"] for r in inventory if r["node"] == node and r["type"] == kind},
                        )
                self.assertEqual(counters["pve_requests"], 7)
            finally:
                server.shutdown()
                worker.join(timeout=5)

    def test_login_may_list_backups_on_a_storage_that_holds_none(self):
        handler, _, _ = load.make_pve_handler(
            ["pve1"], 1, 1, Counter(), threading.Lock(),
            archive_as_of=END, steady_since=END - 300, sample_until=END,
        )
        with load.ThreadedHTTPServer(("127.0.0.1", 0), handler) as server:
            worker = threading.Thread(target=server.serve_forever, daemon=True)
            worker.start()
            try:
                def get(path):
                    with urlopen(f"http://127.0.0.1:{server.server_port}/api2/json{path}", timeout=5) as response:
                        return json.load(response)["data"]

                # Pulse asks for permissions only after an empty listing. It
                # reads a map of path to privileges; a list is an unusable
                # answer that leaves every backup poll incomplete.
                self.assertEqual(get("/nodes/pve1/storage/local/content"), [])
                granted = get("/access/permissions?path=%2Fstorage%2Flocal")
                self.assertEqual(list(granted), ["/storage/local"])
                self.assertEqual(granted["/storage/local"]["Datastore.Allocate"], 1)
            finally:
                server.shutdown()
                worker.join(timeout=5)

    def test_shared_archive_returns_a_large_mixed_response_with_history_per_guest(self):
        nodes = ["pve1", "pve2", "pve3"]
        for vm_count, lxc_count, guest_count in ((6, 5, 35), (60, 50, 330)):
            with self.subTest(guests=guest_count):
                handler, guest_refs, archive = load.make_pve_handler(
                    nodes, vm_count, lxc_count, Counter(), threading.Lock(),
                    archive_as_of=END, steady_since=END - 300, sample_until=END,
                )
                handled = threading.Event()

                class ObservedHandler(handler):
                    def do_GET(self):
                        try:
                            super().do_GET()
                        finally:
                            handled.set()

                with load.ThreadedHTTPServer(("127.0.0.1", 0), ObservedHandler) as server:
                    worker = threading.Thread(target=server.serve_forever, daemon=True)
                    worker.start()
                    try:
                        def get(node, tail):
                            path = f"/api2/json/nodes/{node}/storage{tail}"
                            handled.clear()
                            try:
                                with urlopen(f"http://127.0.0.1:{server.server_port}{path}", timeout=5) as response:
                                    self.assertEqual(response.status, 200)
                                    body = response.read()
                                    self.assertEqual(int(response.headers["Content-Length"]), len(body))
                                    return body
                            finally:
                                self.assertTrue(handled.wait(5))

                        stores = json.loads(get("pve1", ""))["data"]
                        shared = next(store for store in stores if store["storage"] == "nfs-backups")
                        self.assertEqual(shared["shared"], 1)
                        self.assertEqual(set(shared["content"].split(",")), {"backup", "iso", "vztmpl"})
                        route = "/nfs-backups/content"
                        get("pve1", "/local/content")
                        with self.assertRaises(HTTPError) as missing:
                            get("not-a-node", route)
                        self.assertEqual(missing.exception.code, 404)
                        missing.exception.close()
                        with patch.object(load.time, "time_ns", return_value=(END - 301) * 1_000_000_000):
                            body = get("pve1", route)  # startup only
                        with patch.object(load.time, "time_ns", return_value=(END - 45) * 1_000_000_000):
                            self.assertEqual(get("pve2", route), body)
                            filtered = json.loads(get("pve3", route + "?content=backup"))["data"]
                        rows = json.loads(body)["data"]
                        self.assertEqual(len({row["volid"] for row in rows}), len(rows))
                        self.assertEqual(Counter(row["content"] for row in rows),
                                         {"backup": guest_count * 24, "iso": 24, "vztmpl": 24})
                        self.assertEqual(filtered, [row for row in rows if row["content"] == "backup"])
                        self.assertGreater(len(body), 128 * 1024)
                        ids = Counter(row["vmid"] for row in filtered)
                        self.assertEqual(ids, {vmid: 24 for _, _, vmid, _ in guest_refs})
                        self.assertEqual({row["format"] for row in filtered}, {"vma.zst", "tar.zst"})
                        self.assertEqual(len({row["ctime"] for row in filtered}), 24)
                        self.assertEqual(max(row["ctime"] for row in filtered), END - 3600)
                        observation = archive.report(nodes, END)
                        self.assertEqual(observation["body_bytes"], len(body))
                        self.assertEqual(observation["body_sha256"], hashlib.sha256(body).hexdigest())
                        self.assertEqual(observation["nodes"], {
                            "pve1": {"responses": 1, "steady_responses": 0},
                            "pve2": {"responses": 1, "steady_responses": 1},
                            "pve3": {"responses": 0, "steady_responses": 0},
                        })
                    finally:
                        server.shutdown()
                        worker.join(timeout=5)

    def test_failed_archive_writes_and_out_of_window_completions_do_not_count_as_steady(self):
        nodes = ["pve1"]
        handler_type, _, archive = load.make_pve_handler(
            nodes, 1, 1, Counter(), threading.Lock(),
            archive_as_of=END, steady_since=END - 300, sample_until=END,
        )
        handler = object.__new__(handler_type)
        handler.path = "/api2/json/nodes/pve1/storage/nfs-backups/content"
        handler.send_json_body = Mock(side_effect=BrokenPipeError)
        with patch.object(load.time, "time_ns", return_value=(END - 10) * 1_000_000_000):
            with self.assertRaises(BrokenPipeError):
                handler.do_GET()
        self.assertEqual(archive.report(nodes, END)["nodes"]["pve1"],
                         {"responses": 0, "steady_responses": 0})
        handler.send_json_body.side_effect = None
        for at in (END - 300, END, END + 1):
            with patch.object(load.time, "time_ns", return_value=at * 1_000_000_000):
                handler.do_GET()
        self.assertIsNone(archive.report(nodes, END - 1)["window_s"])
        self.assertIsNone(archive.report(nodes, END - 1)["nodes"]["pve1"]["steady_responses"])
        self.assertEqual(archive.report(nodes, END)["nodes"]["pve1"],
                         {"responses": 3, "steady_responses": 2})

    def test_pbs_inventory_uses_shared_comparison_time_not_driver_start(self):
        guests = [("pve", "vm", 100, "vm-100")]

        def served_archive(wall_time):
            with patch.object(load.time, "time", return_value=wall_time):
                handler_type, _, _ = load.make_pbs_handler(
                    "pbs1", guests, 3, Counter(), threading.Lock(), archive_as_of=END,
                )
                handler = object.__new__(handler_type)
                handler.send_json = Mock()
                result = []
                for store in ("store-fast", "store-archive"):
                    for route in ("groups", "snapshots?backup-type=vm&backup-id=100"):
                        handler.path = f"/api2/json/admin/datastore/{store}/{route}"
                        handler.do_GET()
                        result.append(handler.send_json.call_args.args[0])
                return result

        baseline = served_archive(END)
        candidate = served_archive(END + 2)
        self.assertEqual(baseline, candidate)
        for groups, snapshots in zip(candidate[::2], candidate[1::2]):
            self.assertEqual(groups[0]["last-backup"], END - 86400)
            self.assertEqual([row["backup-time"] for row in snapshots],
                             [END - days * 86400 for days in (3, 2, 1)])

    def test_pbs_status_empty_and_duplicate_reads_cannot_cover_snapshot_groups(self):
        guests = [("pve", "vm", 100, "vm-100"), ("pve", "ct", 101, "ct-101")]
        counters = Counter()
        lock = threading.Lock()
        handler_type, total, primary = load.make_pbs_handler("pbs1", guests, 3, counters, lock, archive_as_of=END)
        handler = object.__new__(handler_type)
        handler.send_json = Mock()
        _, _, secondary = load.make_pbs_handler("pbs2", guests, 3, counters, lock, archive_as_of=END)
        self.assertEqual(total, 9)

        def request(path):
            handler.path = f"/api2/json/admin/datastore/{path}"
            handler.do_GET()
            return handler.send_json.call_args.args[0]

        def gaps():
            return load.missing_snapshot_coverage({
                name: {store: row.counts() for store, row in coverage.items()}
                for name, coverage in {"pbs1": primary, "pbs2": secondary}.items()
            })

        request("store-archive/status")
        request("store-archive/groups")
        self.assertEqual(request("store-archive/snapshots?backup-type=ct&backup-id=101"), [])
        self.assertEqual(counters["pbs1_requests"], 3)
        self.assertIn("pbs1/store-archive 0/1", gaps())
        for _ in range(2):
            self.assertEqual(len(request("store-fast/snapshots?backup-type=vm&backup-id=100")), 3)
        self.assertIn("pbs1/store-fast 1/2", gaps())

        handler.send_json.side_effect = BrokenPipeError
        with self.assertRaises(BrokenPipeError):
            request("store-fast/snapshots?backup-type=ct&backup-id=101")
        self.assertIn("pbs1/store-fast 1/2", gaps())
        handler.send_json.side_effect = None

        request("store-fast/snapshots?backup-type=ct&backup-id=101")
        request("store-archive/snapshots?backup-type=vm&backup-id=100")
        self.assertEqual(gaps(), ["pbs2/store-archive 0/1", "pbs2/store-fast 0/2"])

    def test_pbs_status_window_does_not_credit_a_silent_store_with_its_siblings(self):
        start = END - 300
        window = load.PBSObservationWindow(start, END)
        expected = {}
        handlers = {}
        counters = Counter()
        lock = threading.Lock()
        for name in ("pbs1", "pbs2"):
            handler_type, _, expected[name] = load.make_pbs_handler(
                name, [("pve", "vm", 100, "vm-100")], 3, counters, lock, window, archive_as_of=END,
            )
            handlers[name] = object.__new__(handler_type)
            handlers[name].send_json = Mock()

        def request(name, path, offset):
            handler = handlers[name]
            handler.path = f"/api2/json/admin/datastore/{path}"
            with patch.object(load.time, "time_ns", return_value=(start + offset) * 1_000_000_000):
                handler.do_GET()

        for offset in (-1, 0, 30, 60, 210, 270, 300, 301):
            request("pbs1", "store-fast/status", offset)
        request("pbs1", "store-archive/status", 20)
        request("pbs2", "store-fast/status", 290)
        request("pbs2", "store-archive/status", -1)
        request("pbs2", "store-archive/status/unknown", 40)
        request("pbs2", "unknown/status", 40)
        request("pbs2", "store-archive/groups", 40)
        request("pbs2", "store-archive/snapshots?backup-type=vm&backup-id=100", 40)
        handlers["pbs2"].send_json.side_effect = BrokenPipeError
        with self.assertRaises(BrokenPipeError):
            request("pbs2", "store-archive/status", 40)

        # Moving a snapshot response into the window establishes a response
        # for that group, not a per-store status response or a Pulse poll.
        self.assertEqual(expected["pbs2"]["store-archive"].counts(),
                         {"expected_groups": 1, "served_groups": 1})
        self.assertIsNone(window.status_report(expected, END - 1))
        self.assertIsNone(window.status_report({}, END))
        self.assertEqual(window.status_report(expected, END), {
            "window_s": 300,
            "datastores": {
                "pbs1": {
                    "store-archive": {"responses": 1, "longest_gap_ms": 280000},
                    "store-fast": {"responses": 6, "longest_gap_ms": 150000},
                },
                "pbs2": {
                    "store-archive": {"responses": 0, "longest_gap_ms": 300000},
                    "store-fast": {"responses": 1, "longest_gap_ms": 290000},
                },
            },
        })

    def test_pbs_status_window_uses_write_time_before_waiting_for_accounting(self):
        start = END - 300
        window = load.PBSObservationWindow(start, END)
        now_ms = END * 1000 - 1
        body_written = False

        class DelayedAccounting:
            def __enter__(self):
                nonlocal now_ms
                if body_written:
                    now_ms += 2  # The accounting lock becomes available outside the window.

            def __exit__(self, *_):
                pass

        def write_body(_):
            nonlocal body_written
            body_written = True

        handler_type, _, stores = load.make_pbs_handler(
            "pbs1", [], 3, Counter(), DelayedAccounting(), window, archive_as_of=END,
        )
        handler = object.__new__(handler_type)
        handler.path = "/api2/json/admin/datastore/store-fast/status"
        handler.send_json = Mock(side_effect=write_body)
        with patch.object(load.time, "time_ns", side_effect=lambda: now_ms * 1_000_000):
            handler.do_GET()

        self.assertGreater(now_ms, END * 1000)
        row = window.status_report({"pbs1": stores}, END)["datastores"]["pbs1"]["store-fast"]
        self.assertEqual(row, {"responses": 1, "longest_gap_ms": 299_999})

    def test_pbs_status_window_counts_writes_accounted_in_reverse_order(self):
        start = END - 300
        window = load.PBSObservationWindow(start, END)
        completion_times = [(start + offset) * 1000 for offset in (100, 200)]
        for i in (1, 0):
            window.observe_status("pbs1", "store-fast", completion_times[i], i + 1)

        report = window.status_report(
            {"pbs1": {"store-fast": load.SnapshotCoverage(0)}}, END,
            {("pbs1", "store-fast"): {i + 1: ms + 1 for i, ms in enumerate(completion_times)}},
        )
        self.assertEqual(report["datastores"]["pbs1"]["store-fast"], {
            "responses": 2, "longest_gap_ms": 100_000,
            "applied_used_values": 2, "longest_applied_gap_ms": 100_001,
        })

    def test_pbs_snapshot_window_distinguishes_warmup_and_completed_listings(self):
        start = END - 300
        window = load.PBSObservationWindow(start, END)
        guests = [("pve", "vm", 100, "vm-100"), ("pve", "ct", 101, "ct-101")]
        handler_type, _, stores = load.make_pbs_handler(
            "pbs1", guests, 3, Counter(), threading.Lock(), window, archive_as_of=END,
        )
        handler = object.__new__(handler_type)
        handler.send_json = Mock()
        fast_vm = "store-fast/snapshots?backup-type=vm&backup-id=100"
        fast_ct = "store-fast/snapshots?backup-type=ct&backup-id=101"
        archive_vm = "store-archive/snapshots?backup-type=vm&backup-id=100"

        def request(path, offset):
            handler.path = f"/api2/json/admin/datastore/{path}"
            with patch.object(load.time, "time_ns", return_value=(start + offset) * 1_000_000_000):
                handler.do_GET()

        for path in (fast_vm, fast_ct, archive_vm):
            request(path, -1)
        request("store-archive/status", 15)
        request("store-archive/groups", 15)
        request("store-archive/snapshots?backup-type=ct&backup-id=101", 15)
        request(fast_vm, 0)
        request(fast_vm, 300)
        request(archive_vm, 301)
        request(fast_vm.replace("?", "/extra?"), 20)  # not the snapshot listing path
        handler.send_json.side_effect = BrokenPipeError
        with self.assertRaises(BrokenPipeError):
            request(fast_ct, 15)

        self.assertIsNone(window.snapshot_report({"pbs1": stores}, END - 1))
        self.assertIsNone(window.snapshot_report({}, END))
        self.assertEqual(window.snapshot_report({"pbs1": stores}, END), {
            "window_s": 300,
            "datastores": {"pbs1": {
                "store-fast": {"expected_groups": 2, "served_groups": 1, "completed_responses": 2},
                "store-archive": {"expected_groups": 1, "served_groups": 0, "completed_responses": 0},
            }},
        })
        self.assertEqual(stores["store-fast"].counts(), {"expected_groups": 2, "served_groups": 2})
        self.assertEqual(stores["store-archive"].counts(), {"expected_groups": 1, "served_groups": 1})
        status = window.status_report({"pbs1": stores}, END)
        self.assertEqual(status["datastores"]["pbs1"]["store-archive"]["responses"], 1)

    def setUp(self):
        self.expected = {("qemu", "vm-100"), ("lxc", "ct-101")}
        self.stats = load.DashboardStats(expected_guests=self.expected)
        self.initial = False

    def frame(self, message_type, **data):
        payload = json.dumps({"type": message_type, "data": data}).encode()
        self.initial = load.record_ws_message(1, payload, self.stats, self.initial)

    def frame_at(self, timestamp_s, message_type, **data):
        with patch.object(load.time, "time_ns", return_value=timestamp_s * 1_000_000_000):
            self.frame(message_type, **data)

    def test_matched_pbs_usage_readings_require_fixture_and_dashboard_evidence_in_window(self):
        start = END - 300
        window = load.PBSObservationWindow(start, END)
        self.stats.poll_window = load.GuestPollWindow(start, END)
        self.stats.expected_pbs = {"footprint-pbs1": "pbs1"}
        handler_type, _, stores = load.make_pbs_handler(
            "pbs1", [], 3, Counter(), threading.Lock(), window, archive_as_of=END,
        )
        handler = object.__new__(handler_type)
        handler.send_json = Mock()

        def status(name, stamp):
            handler.path = f"/api2/json/admin/datastore/{name}/status"
            with patch.object(load.time, "time_ns", return_value=stamp * 1_000_000_000):
                handler.do_GET()
            return handler.send_json.call_args.args[0]["used"]

        def reading(value, name="store-fast"):
            return {"pbs": {"datastores": [{"name": name, "used": value}]}}

        def delta(stamp, **fields):
            self.frame_at(stamp, "rawData", resourceDelta={
                "upserts": [{"id": "pbs-row", **fields}],
            })

        warmup = status("store-fast", start - 1)
        self.frame_at(start, "initialState", resources=[
            {"id": "pbs-row", "name": "footprint-pbs1", **reading(warmup)},
        ])
        first = status("store-fast", start + 1)
        delta(start + 2, **reading(first))
        delta(start + 3, **reading(first))
        delta(start + 4, lastSeen=(start + 4) * 1000)
        skipped = status("store-fast", start + 59)
        second = status("store-fast", start + 60)
        delta(start + 61, **reading(second))
        archive = status("store-archive", start + 120)
        delta(start + 121, **reading(archive))  # wrong datastore
        delta(END - 6, **reading(skipped))  # older but never observed
        delta(END - 5, **reading(first))  # replay must not refresh coverage
        late = status("store-fast", END - 1)
        delta(END + 1, **reading(late))

        report = window.status_report({"pbs1": stores}, END + 1, self.stats.pbs_used)
        self.assertEqual(report["datastores"]["pbs1"]["store-fast"]["responses"], 4)
        self.assertEqual(report["datastores"]["pbs1"]["store-fast"]["applied_used_values"], 2)
        self.assertEqual(report["datastores"]["pbs1"]["store-fast"]["longest_applied_gap_ms"],
                         (END - start - 61) * 1000)
        self.assertEqual(report["datastores"]["pbs1"]["store-archive"]["responses"], 1)
        self.assertEqual(report["datastores"]["pbs1"]["store-archive"]["applied_used_values"], 0)

    def test_pbs_dashboard_can_see_body_before_fixture_accounts_for_response(self):
        start = END - 300
        window = load.PBSObservationWindow(start, END)
        self.stats.poll_window = load.GuestPollWindow(start, END)
        self.stats.expected_pbs = {"footprint-pbs1": "pbs1"}
        handler_type, _, stores = load.make_pbs_handler(
            "pbs1", [], 3, Counter(), threading.Lock(), window, archive_as_of=END,
        )
        handler = object.__new__(handler_type)
        handler.path = "/api2/json/admin/datastore/store-fast/status"

        self.frame_at(start, "initialState", resources=[])

        def respond(offset_ms, *, account_later=False):
            observed_ms = start * 1_000 + offset_ms
            accounted_ms = observed_ms + (1 if account_later else -1)

            def observe_body(payload):
                with patch.object(load.time, "time_ns", return_value=observed_ms * 1_000_000):
                    self.frame("rawData", resourceDelta={"upserts": [{
                        "id": "pbs-row",
                        "name": "footprint-pbs1",
                        "pbs": {"datastores": [{"name": "store-fast", "used": payload["used"]}]},
                    }]})

            # During the middle response the body is already visible before
            # the fixture can account for the successful write.
            handler.send_json = Mock(side_effect=observe_body if account_later else None)
            with patch.object(load.time, "time_ns", return_value=accounted_ms * 1_000_000):
                handler.do_GET()
            if not account_later:
                observe_body(handler.send_json.call_args.args[0])

        respond(2_500)
        respond(150_000, account_later=True)
        respond(299_500)

        result = window.status_report({"pbs1": stores}, END, self.stats.pbs_used)
        self.assertEqual(result["datastores"]["pbs1"]["store-fast"], {
            "responses": 3,
            "longest_gap_ms": 149_498,
            "applied_used_values": 3,
            "longest_applied_gap_ms": 149_500,
        })

    def test_state_traffic_without_guest_rows_does_not_establish_coverage(self):
        self.frame("initialState", resources=[])
        self.frame("rawData", lastUpdate=200)
        self.assertEqual(self.stats.ws_state_updates, 1)
        self.assertEqual(self.stats.missing_guests(), self.expected)

    def test_guest_coverage_follows_new_rows_partial_patches_and_removals(self):
        self.frame("initialState", resources=[{"id": "a", "technology": "qemu", "name": "vm-100"}])
        self.assertEqual(self.stats.missing_guests(), {("lxc", "ct-101")})
        self.frame("rawData", resourceDelta={"upserts": [
            {"id": "a", "cpu": {"current": 0.3}},
            {"id": "b", "technology": "lxc", "name": "ct-101"},
        ]})
        self.assertFalse(self.stats.missing_guests())
        self.frame("rawData", resourceDelta={"upserts": [{"id": "b", "technology": "docker"}], "removed": ["a"]})
        self.assertEqual(self.stats.missing_guests(), self.expected)

    def test_withheld_or_replaced_state_cannot_reuse_previous_guests(self):
        rows = [
            {"id": "a", "technology": "qemu", "name": "vm-100"},
            {"id": "b", "technology": "lxc", "name": "ct-101"},
        ]
        self.frame("initialState", resources=rows)
        self.frame("rawData", resources=[])
        self.assertEqual(self.stats.missing_guests(), self.expected)
        self.frame("rawData", resources=rows)
        self.assertFalse(self.stats.missing_guests())
        self.frame("stateTooLarge", supersedes="rawData")
        self.frame("rawData", resourceDelta={"upserts": rows})
        self.assertFalse(self.initial)
        self.assertEqual(self.stats.missing_guests(), self.expected)
        self.frame("initialState", resources=rows[:1])
        self.assertEqual(self.stats.missing_guests(), {("lxc", "ct-101")})

    def test_a_retained_roster_or_unrelated_update_does_not_prove_late_collection(self):
        old = (END - 270) * 1000
        self.frame("initialState", resources=[
            {"id": "a", "technology": "qemu", "name": "vm-100", "lastSeen": old},
            {"id": "b", "technology": "lxc", "name": "ct-101", "lastSeen": old},
        ])
        self.frame("rawData", resourceDelta={"upserts": [
            {"id": "a", "lastSeen": (END - 60) * 1000},
            {"id": "b", "updatedAt": (END - 5) * 1000},
        ]})
        self.assertFalse(self.stats.missing_guests())
        self.assertEqual(self.stats.missing_recent_guests(END - 300, END), {("lxc", "ct-101")})
        self.frame("rawData", resourceDelta={"upserts": [
            {"id": "b", "lastSeen": (END - 2) * 1000 + 321},
        ]})
        self.assertFalse(self.stats.missing_recent_guests(END - 300, END))

    def test_missing_or_invalid_times_and_previous_run_do_not_prove_a_poll(self):
        for timestamp in ((END - 31) * 1000, END * 1000 + 1, END - 1,
                          "2026-11-21T00:04:59Z", str(END * 1000), END * 1000.0, 0, True, None):
            with self.subTest(timestamp=timestamp):
                self.frame("initialState", resources=[
                    {"id": "a", "technology": "qemu", "name": "vm-100", "lastSeen": timestamp},
                    {"id": "b", "technology": "lxc", "name": "ct-101"},
                ])
                self.assertFalse(self.stats.missing_guests())
                self.assertEqual(self.stats.missing_recent_guests(END - 30, END), self.expected)

    def test_recent_sighting_stays_bound_to_the_guest_and_current_inventory(self):
        self.frame("initialState", resources=[
            {"id": "a", "technology": "qemu", "name": "vm-100", "lastSeen": (END - 9) * 1000},
            {"id": "b", "technology": "lxc", "name": "ct-101", "lastSeen": (END - 8) * 1000},
        ])
        self.frame("rawData", resourceDelta={"upserts": [{"id": "a", "cpu": {"current": 0.3}}]})
        self.assertFalse(self.stats.missing_recent_guests(END - 300, END))
        self.frame("rawData", resourceDelta={"upserts": [
            {"id": "c", "technology": "qemu", "name": "vm-100"},
        ], "removed": ["a"]})
        self.assertEqual(self.stats.missing_recent_guests(END - 300, END), {("qemu", "vm-100")})
        self.frame("rawData", resourceDelta={"upserts": [
            {"id": "b", "technology": "qemu", "name": "vm-100"},
        ]})
        self.assertEqual(self.stats.missing_recent_guests(END - 300, END), self.expected)

    def test_late_recovery_does_not_hide_a_mid_window_guest_sighting_gap(self):
        start = END - 300
        self.stats.poll_window = window = load.GuestPollWindow(start, END)
        self.frame_at(start + 10, "initialState", resources=[
            {"id": "a", "technology": "qemu", "name": "vm-100", "lastSeen": (start + 10) * 1000},
            {"id": "b", "technology": "lxc", "name": "ct-101", "lastSeen": (start + 10) * 1000},
        ])
        for offset in range(20, 300, 10):
            current_ms = (start + offset) * 1000
            lxc = {"id": "b", "updatedAt": current_ms, "cpu": {"current": 0.5}}
            if offset in (140, 290):
                lxc["lastSeen"] = current_ms
            self.frame_at(start + offset, "rawData", resourceDelta={"upserts": [
                {"id": "a", "lastSeen": current_ms}, lxc,
            ]})

        self.assertFalse(self.stats.missing_recent_guests(start, END))
        self.assertEqual(window.report(self.expected, END), {
            "window_s": 300, "limit_s": 60, "guests_with_sightings": 2, "longest_gap_ms": 150000,
            "guests_over_limit": ["lxc/ct-101"],
        })

    def test_window_boundaries_missing_guests_and_late_frames_stay_distinct(self):
        start = END - 180
        self.stats.poll_window = window = load.GuestPollWindow(start, END)
        self.frame_at(start + 30, "initialState", resources=[
            {"id": "a", "technology": "qemu", "name": "vm-100", "lastSeen": (start - 1) * 1000},
            {"id": "b", "technology": "lxc", "name": "ct-101", "lastSeen": (start + 60) * 1000},
        ])
        for offset in (60, 120):
            self.frame_at(start + offset, "rawData", resourceDelta={"upserts": [
                {"id": "a", "lastSeen": (start + offset) * 1000},
            ]})
        self.frame_at(start + 130, "rawData", resourceDelta={"upserts": [
            {"id": "a", "lastSeen": (start + 75) * 1000},
            {"id": "b", "lastSeen": (start - 1) * 1000},
        ]})
        self.frame_at(END + 1, "rawData", resourceDelta={"upserts": [
            {"id": "b", "lastSeen": END * 1000},
        ]})

        self.assertIsNone(window.report(self.expected, END - 1))
        self.assertEqual(window.report(self.expected, END), {
            "window_s": 180, "limit_s": 60, "guests_with_sightings": 1, "longest_gap_ms": 180000,
            "guests_over_limit": ["lxc/ct-101"],
        })

    def test_only_the_first_lxc_holds_memory_past_the_default_trigger(self):
        nodes = ["pve1", "pve2", "pve3"]
        handler, guest_refs, _ = load.make_pve_handler(
            nodes, 6, 5, Counter(), threading.Lock(),
            archive_as_of=END, steady_since=END - 300, sample_until=END,
        )
        canary = load.alert_canary(guest_refs)
        self.assertEqual(canary, ("pve1", "ct", 107, "ct-107"))
        with load.ThreadedHTTPServer(("127.0.0.1", 0), handler) as server:
            worker = threading.Thread(target=server.serve_forever, daemon=True)
            worker.start()
            try:
                def get(path):
                    with urlopen(f"http://127.0.0.1:{server.server_port}/api2/json{path}", timeout=5) as response:
                        return json.load(response)["data"]

                for path in ("/cluster/resources?type=vm", "/nodes/pve1/lxc"):
                    ratios = {row["vmid"]: row["mem"] / row["maxmem"] for row in get(path)}
                    self.assertTrue(0.90 < ratios.pop(107) < 0.95, path)
                    self.assertLess(max(ratios.values()), 0.85, path)
                status = get("/nodes/pve1/lxc/107/status/current")
                self.assertTrue(0.90 < status["mem"] / status["maxmem"] < 0.95)
                other = get("/nodes/pve1/lxc/108/status/current")
                self.assertLess(other["mem"] / other["maxmem"], 0.85)
            finally:
                server.shutdown()
                worker.join(timeout=5)


def canary_alert(alert_id="alert-mem", **status):
    return {"id": alert_id, "type": "memory", "resourceName": "ct-107", "metricStatus": status}


def iso(seconds, fraction=".000456789"):
    stamp = datetime.fromtimestamp(seconds, timezone.utc).strftime("%Y-%m-%dT%H:%M:%S")
    return f"{stamp}{fraction}Z"


class AlertEvaluationWindowTests(unittest.TestCase):
    def setUp(self):
        self.start = END - 300
        self.window = load.AlertEvaluationWindow(self.start, END)
        self.stats = load.DashboardStats(alert_canary="ct-107", alert_window=self.window)
        self.initial = False

    def frame_at(self, timestamp_s, message_type, **data):
        payload = json.dumps({"type": message_type, "data": data}).encode()
        with patch.object(load.time, "time_ns", return_value=timestamp_s * 1_000_000_000):
            self.initial = load.record_ws_message(1, payload, self.stats, self.initial)

    def evaluate(self, offset, value, alert_id="alert-mem"):
        self.frame_at(self.start + offset, "rawData", activeAlertsDelta={"upserts": [
            {"id": alert_id, "metricStatus": {"observedAt": iso(self.start + offset), "value": value}},
        ]})

    def test_nanosecond_and_offset_times_parse_and_naive_or_invalid_times_do_not(self):
        self.assertEqual(load.iso_millis("2026-12-14T05:00:01.987654321Z"), 1797224401987)
        self.assertEqual(load.iso_millis("2026-12-14T06:00:01.5+01:00"), 1797224401500)
        self.assertEqual(load.iso_millis("2026-12-14T05:00:01Z"), 1797224401000)
        for value in ("2026-12-14T05:00:01", "0001-01-01T00:00:00Z", "", "soon", 1797224401000, None):
            with self.subTest(value=value):
                self.assertIsNone(load.iso_millis(value))

    def test_repeated_changing_evaluations_throughout_the_window_are_complete(self):
        self.frame_at(self.start - 10, "initialState", activeAlerts=[
            canary_alert(observedAt=iso(self.start - 10), value=91.0),
        ])
        for offset in range(5, 300, 5):
            self.evaluate(offset, 91.0 + (offset % 15) / 10)
        self.assertEqual(self.window.report(END), {
            "window_s": 300, "limit_s": 60, "evaluations": 59, "distinct_values": 3, "alerts": 1,
            "longest_gap_ms": 5000, "complete": True,
        })

    def test_a_retained_alert_or_unchanged_reading_is_not_continued_evaluation(self):
        # Opened before sampling and only re-sent: no evaluation in the window.
        self.frame_at(self.start - 10, "initialState", activeAlerts=[
            canary_alert(observedAt=iso(self.start - 10), value=91.0),
        ])
        self.frame_at(self.start + 100, "rawData", activeAlerts=[
            canary_alert(observedAt=iso(self.start - 10), value=91.0),
        ])
        self.frame_at(self.start + 150, "rawData", activeAlertsDelta={"upserts": [
            {"id": "alert-mem", "lastSeen": iso(self.start + 150)},
        ]})
        self.assertEqual(self.window.report(END)["evaluations"], 0)
        # New times with a frozen value do not show readings being applied.
        for offset in range(160, 300, 10):
            self.evaluate(offset, 91.0)
        report = self.window.report(END)
        self.assertEqual((report["evaluations"], report["distinct_values"]), (14, 1))
        self.assertFalse(report["complete"])

    def test_other_alerts_late_frames_and_future_times_do_not_count(self):
        self.frame_at(self.start, "initialState", activeAlerts=[
            canary_alert(observedAt=iso(self.start), value=91.0),
            {"id": "cpu", "type": "cpu", "resourceName": "ct-107",
             "metricStatus": {"observedAt": iso(self.start + 20), "value": 95.0}},
            {"id": "other", "type": "memory", "resourceName": "ct-108",
             "metricStatus": {"observedAt": iso(self.start + 20), "value": 95.0}},
        ])
        self.evaluate(30, 92.0, alert_id="cpu")
        self.evaluate(30, 92.0, alert_id="other")
        # Status stamped after the frame that carried it, then a frame after sampling.
        self.frame_at(self.start + 40, "rawData", activeAlertsDelta={"upserts": [
            {"id": "alert-mem", "metricStatus": {"observedAt": iso(self.start + 41), "value": 93.0}},
        ]})
        self.frame_at(END + 1, "rawData", activeAlertsDelta={"upserts": [
            {"id": "alert-mem", "metricStatus": {"observedAt": iso(END), "value": 94.0}},
        ]})
        self.assertEqual(self.window.report(END), {
            "window_s": 300, "limit_s": 60, "evaluations": 1, "distinct_values": 1, "alerts": 1,
            "longest_gap_ms": 300000, "complete": False,
        })

    def test_removed_or_withheld_alerts_cannot_be_patched_back_into_evidence(self):
        self.frame_at(self.start, "initialState", activeAlerts=[
            canary_alert(observedAt=iso(self.start), value=91.0),
        ])
        self.frame_at(self.start + 10, "rawData", activeAlertsDelta={"removed": ["alert-mem"]})
        self.evaluate(20, 92.0)
        self.assertEqual(self.stats.alerts["alert-mem"], {
            "id": "alert-mem", "metricStatus": {"observedAt": iso(self.start + 20), "value": 92.0},
        })
        self.frame_at(self.start + 30, "stateTooLarge", supersedes="rawData")
        self.assertEqual(self.stats.alerts, {})
        self.evaluate(40, 93.0)
        self.assertEqual(self.stats.alerts, {})
        self.assertEqual(self.window.report(END)["evaluations"], 1)

    def test_a_mid_window_evaluation_gap_fails_even_with_later_recovery(self):
        self.frame_at(self.start, "initialState", activeAlerts=[
            canary_alert(observedAt=iso(self.start), value=91.0),
        ])
        for offset in (*range(10, 100, 10), *range(200, 300, 10)):
            self.evaluate(offset, 91.0 + offset / 1000)
        report = self.window.report(END)
        self.assertEqual(report["longest_gap_ms"], 110000)
        self.assertFalse(report["complete"])
        self.assertIsNone(self.window.report(END - 1))


if __name__ == "__main__":
    unittest.main()
