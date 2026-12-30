#!/usr/bin/env python3
"""Compare steady-state memory from compare_release_memory.sh samples (#1803).

Usage: summarize_release_memory.py OUTPUT_DIR DURATION_SECONDS INTERVAL_SECONDS
       [BASELINE_WAIT_STATUS CANDIDATE_WAIT_STATUS [STABLE_TAG BASELINE_SHA CANDIDATE_SHA]]

Reads both sample files from the output directory and uses the final third of
the planned duration for both builds. Writes an incomplete observation instead
of a memory verdict if either sample file does not cover that window. Otherwise
exits 1 when the candidate's resident memory exceeds both the percentage
tolerance and the absolute slack. Requiring both keeps small installs' noise
from failing it.

The watch passes its two worker wait statuses. A failed worker makes the
comparison incomplete even if its sample timestamps cover the window.
A failed mixed-estate worker also names the load driver whose wait status
it reports, since either driver can end that run.

The verdict uses resident memory independently of the optional mapping
breakdown. Class medians are not estimated from a partially observed window.

It reports Linux's process RSS high-water mark through the last regular sample
and separately at the end of sampling before profiling. Neither is cgroup
usage or affects the verdict.
An incomplete run retains each side's last peak reading with its own elapsed
time and no delta; the sides may have run for different lengths of time.

Over the same final third it also reports CPU (percent of one core) and disk
writes extrapolated to a day (#2199, #1966). CPU is reported, not gated. Disk
writes have a budget on every estate: the run exits 1 when the candidate's
write_bytes exceed the baseline's by more than both a percentage and an
absolute slack. In the seven nightly runs of 19-25 December 2026 the candidate
grew by at most 27% and 292 MiB/day over stable, except one Proxmox night at
5.8 times stable, when every poll with an unread storage rewrote all backup
history (fixed in #7444). That night passed. PULSE_WRITE_GATE=0 reports
without failing.
A run without I/O accounting says the budget was not checked.

A measured comparison also reports each build's Go runtime heap counters from
one runtime.MemStats read taken with the ordinary heap profile after sampling:
the GC heap goal, the heap allocated at the read, idle heap spans not yet
returned to the OS, bytes allocated since start and completed GC cycles. They
separate live-data growth from allocation churn and retained idle spans in the
Go heap mapping (#1803). A missing or incomplete read is unavailable, not zero.

The estate file names what was measured. For the agents estate the summary
also shows each driver's accepted reports and dashboard traffic. For the
Proxmox estate it shows fixture polling and sightings. A measured Proxmox
result also carries the same steady-polling, applied PBS usage, PBS snapshot-listing and
post-sample Backups inventory limits as the Markdown report, under
proxmox_comparison_limits. Empty lists
mean those checks raised no limits, not that the workloads were equivalent.
An incomplete measurement omits the field but can still retain raw traffic
observations. The mixed estate runs both drivers against one Pulse, so its
summary carries both drivers' evidence and limits, and like the Proxmox estate
states RSS change as an observation. Setting PULSE_MEMORY_GATE=0
reports memory without failing on growth, for an estate whose noise is not yet
known.

The candidate-build file says what the candidate binary was built from. For a
modules build (the baseline source with the candidate's go.mod and go.sum) the
summary says so and result.json carries candidate_build; an ordinary source
build keeps its original output. Identical module files make the pair two
builds of the same source, which measures run-to-run variation instead.
"""

from __future__ import annotations

import csv
import json
import os
import re
import statistics
import sys
from pathlib import Path

COLUMNS = ("rss_kib", "go_heap_kib", "go_other_kib", "anon_other_kib", "file_kib")
LABELS = {
    "rss_kib": "Resident",
    "go_heap_kib": "Go heap",
    "go_other_kib": "Go runtime",
    "anon_other_kib": "Outside Go (SQLite and C allocations)",
    "file_kib": "File pages",
}
ACTIVITY_LABELS = {
    "cpu_pct": ("CPU", "% of one core"),
    "write_mib_per_day": ("Disk writes (write_bytes)", "MiB/day"),
    "wchar_mib_per_day": ("Bytes passed to write-like calls (wchar)", "MiB/day"),
}
# One runtime.MemStats read per build (/debug/pprof/heap?debug=1). Byte rows
# are reported in MiB; the GC cycle count is reported as is.
MEMSTATS_FIELDS = ("HeapAlloc", "HeapIdle", "HeapReleased", "NextGC", "TotalAlloc", "NumGC")
RUNTIME_HEAP_ROWS = (
    ("next_gc_bytes", "GC heap goal (from the heap live at the last collection)", "MiB"),
    ("heap_alloc_bytes", "Heap allocated at the read (live and not yet collected)", "MiB"),
    ("heap_idle_retained_bytes", "Idle heap spans not returned to the OS", "MiB"),
    ("total_alloc_bytes", "Allocated since start", "MiB"),
    ("num_gc", "Completed GC cycles", "count"),
)
ESTATES = {
    "mock": "the fixed small mock estate (2 nodes, 24 guests, a Docker host with 10 containers)",
    "agents": "a real Pulse fed by synthetic Unified Agents and one connected dashboard",
    "proxmox": "a real Pulse polling a synthetic 3-node Proxmox VE cluster (35 guests), 2 PBS servers, and one connected dashboard",
    "mixed": "one real Pulse fed by synthetic Unified Agents while it polls a synthetic 3-node Proxmox VE cluster "
             "(35 guests) and 2 PBS servers, with each driver's connected dashboard",
}
# Which load drivers each estate runs against its Pulse.
LOAD_DRIVERS = ("agents", "proxmox")
AGENT_ESTATES = ("agents", "mixed")
PROXMOX_ESTATES = ("proxmox", "mixed")
SECONDS_PER_DAY = 86400
MIB = 1024 * 1024
CHILD_WAIT_LABELS = {
    "pulse_wait_status_before_stop": "Pulse wait status before the watch's stop",
    "pulse_wait_status_after_stop_request": "Pulse wait status after the watch's TERM request",
    "driver_wait_status_before_stop": "load driver wait status before the watch's stop",
    "driver_wait_status": "load driver wait status",
}


def sample_kib(value: str | None) -> int | None:
    try:
        kib = int(value or "")
    except ValueError:
        return None
    return kib if kib >= 0 else None


def read_sample_points(path: Path, end: int) -> list[tuple[int, dict[str, str]]]:
    try:
        with path.open(newline="") as handle:
            rows = [row for row in csv.DictReader(handle, delimiter="\t") if row.get("rss_kib")]
    except OSError as exc:
        raise ValueError("RSS sample file unavailable") from exc
    try:
        elapsed = [int(row["elapsed_s"]) for row in rows]
    except (KeyError, TypeError, ValueError) as exc:
        raise ValueError("invalid RSS sample timestamps") from exc
    if elapsed and (elapsed[0] < 0 or elapsed[-1] > end
                    or any(b <= a for a, b in zip(elapsed, elapsed[1:]))):
        raise ValueError("RSS sample timestamps must increase within the planned duration")
    return list(zip(elapsed, rows))


def steady_window(points: list[tuple[int, dict[str, str]]], start: int, end: int,
                  max_gap: int) -> tuple[list[dict[str, str]], dict]:
    """Require observations across the fixed window, not just anywhere in the run."""
    points = [(when, row) for when, row in points if when >= start]
    if any(None in row or None in row.values() for _, row in points):
        raise ValueError("misaligned RSS sample fields in the planned final third")
    if any(sample_kib(row["rss_kib"]) is None for _, row in points):
        raise ValueError("invalid resident memory sample in the planned final third")
    if len(points) < 3:
        raise ValueError(f"only {len(points)} RSS samples in the planned final third (need at least 3)")
    times = [when for when, _ in points]
    boundaries = [start, *times, end]
    left, right = max(zip(boundaries, boundaries[1:]), key=lambda pair: pair[1] - pair[0])
    if right - left > max_gap:
        raise ValueError(f"no RSS sample across {left}–{right} s (maximum gap {max_gap} s)")
    return [row for _, row in points], {"first_s": times[0], "last_s": times[-1], "count": len(times)}


def steady_state(rows: list[dict[str, str]]) -> dict[str, float | None]:
    readings = {}
    for column in COLUMNS:
        values = [sample_kib(row.get(column)) for row in rows]
        observed = [value for value in values if value is not None]
        readings[column] = statistics.median(observed) if len(observed) == len(rows) else None
    return readings


def rss_high_water_kib(row: dict[str, str]) -> int | None:
    """Process VmHWM from this sample, not the maximum sampled VmRSS."""
    return sample_kib(row.get("rss_hwm_kib")) or None


def last_process_peak(points: list[tuple[int, dict[str, str]]]) -> dict | None:
    if not points:
        return None
    when, row = points[-1]
    if None in row or None in row.values():
        return None
    rss = sample_kib(row["rss_kib"])
    peak = rss_high_water_kib(row)
    if rss is None or peak is None or peak < rss:
        return None
    return {"elapsed_s": when, "rss_high_water_kib": peak}


def end_process_peak(out: Path, label: str, duration: int, interval: int, last: dict | None) -> dict | None:
    """Read the separately timed pre-profile observation, not a steady sample."""
    try:
        elapsed, rss, peak = (out / f"end-peak-{label}.tsv").read_text().rstrip("\n").split("\t")
        when = int(elapsed)
    except (OSError, ValueError):
        return None
    if not duration <= when <= duration + interval:
        return None
    observed = last_process_peak([(when, {"rss_kib": rss, "rss_hwm_kib": peak})])
    if last and observed and observed["rss_high_water_kib"] < last["rss_high_water_kib"]:
        return None
    return observed


def counter_rate(tail: list[dict[str, str]], column: str) -> float | None:
    """Per-second increase of a cumulative counter across the window, or None."""
    points = [(int(row["elapsed_s"]), float(row[column])) for row in tail if (row.get(column) or "").strip()]
    if len(points) < 2 or points[-1][0] <= points[0][0]:
        return None
    (start, first), (end, last) = points[0], points[-1]
    return max(last - first, 0.0) / (end - start)


def activity(rows: list[dict[str, str]], clk_tck: float) -> dict[str, float | None]:
    ticks = counter_rate(rows, "cpu_ticks")
    writes = counter_rate(rows, "write_bytes")
    wchar = counter_rate(rows, "wchar_bytes")
    return {
        "cpu_pct": None if ticks is None else 100 * ticks / clk_tck,
        "write_mib_per_day": None if writes is None else writes * SECONDS_PER_DAY / MIB,
        "wchar_mib_per_day": None if wchar is None else wchar * SECONDS_PER_DAY / MIB,
    }


def write_budget_exceeded(base: float | None, cand: float | None, tolerance_pct: float, slack: float) -> bool | None:
    """Whether disk writes grew past both limits, or None when either rate is missing."""
    if base is None or cand is None:
        return None
    return cand - base > slack and cand > base * (1 + tolerance_pct / 100)


def read_clk_tck(out: Path) -> float:
    try:
        return float((out / "clk_tck").read_text().strip())
    except (OSError, ValueError):
        return 100.0


def read_estate(out: Path) -> str:
    try:
        return (out / "estate").read_text().strip() or "mock"
    except OSError:
        return "mock"


CANDIDATE_BUILDS = ("source", "modules-changed", "modules-identical")


def read_candidate_build(out: Path) -> str:
    """Return what the candidate was built from; unreadable means unknown."""
    try:
        build = (out / "candidate-build").read_text().strip()
    except OSError:
        return "source"
    return build if build in CANDIDATE_BUILDS else "unknown"


def candidate_build_lines(build: str, source: dict) -> list[str]:
    if build == "source":
        return []
    tag = source.get("sources", {}).get("baseline", {}).get("tag")
    candidate_sha = source.get("sources", {}).get("candidate", {}).get("sha")
    baseline_name = f"`{tag}` source" if tag else "baseline source"
    modules_from = f"`{candidate_sha}`" if candidate_sha else "the candidate tree"
    if build == "unknown":
        return ["", "The candidate build record is unreadable, so this pair's candidate binary is not identified."]
    lines = ["", f"Candidate binary: the {baseline_name} built with the Go module requirements "
                 f"(`go.mod`, `go.sum`) from {modules_from}. A difference here comes from "
                 "dependency or toolchain changes, not Pulse code."]
    if build == "modules-identical":
        lines += ["", "Both builds declare identical module files, so this pair is two builds of the "
                      "same source: it measures run-to-run variation, not a dependency change."]
    return lines


def read_agent_stats(out: Path, label: str) -> dict | None:
    try:
        return json.loads((out / f"agents-{label}.json").read_text())
    except (OSError, ValueError):
        return None


def read_proxmox_stats(out: Path, label: str) -> dict | None:
    try:
        stats = json.loads((out / f"proxmox-{label}.json").read_text())
    except (OSError, ValueError):
        return None
    if not isinstance(stats, dict) or not stats:
        return None
    try:
        readback = json.loads((out / f"proxmox-backups-{label}.json").read_text())
    except (OSError, ValueError):
        return stats
    if isinstance(readback, dict):
        stats["backups_readback"] = readback
    return stats


def backup_readback(stats: dict | None, source: str) -> dict:
    if stats is None:
        return {}
    observations = stats.get("backups_readback")
    readback = observations.get(source) if isinstance(observations, dict) else None
    return readback if isinstance(readback, dict) else {}


def observed_backup_count(readback: dict) -> int | None:
    rows = readback.get("rows")
    if readback.get("status") == "observed" and type(rows) is int and rows >= 0:
        return rows
    return None


def observed_pbs_datastores(readback: dict, total: int) -> dict[tuple[str, str], int] | None:
    breakdown = readback.get("rows_by_datastore")
    if not isinstance(breakdown, dict):
        return None
    counts = {}
    for instance, stores in breakdown.items():
        if not instance.strip() or not isinstance(stores, dict) or not stores:
            return None
        for datastore, rows in stores.items():
            if not datastore.strip() or type(rows) is not int or rows <= 0:
                return None
            counts[instance, datastore] = rows
    return counts if sum(counts.values()) == total else None


def backup_rows(stats: dict | None, source: str) -> str:
    readback = backup_readback(stats, source)
    rows = observed_backup_count(readback)
    if rows is not None:
        return str(rows)
    status = readback.get("status")
    code = readback.get("http_status")
    if status == "http-unavailable" and type(code) is int and 100 <= code <= 599:
        return f"unavailable (HTTP {code})"
    if status == "transport-unavailable":
        return "unavailable (transport)"
    if status == "invalid-inventory":
        return "unavailable (invalid inventory)"
    return "n/a"


def pve_archive_readback_limits(baseline: dict | None, candidate: dict | None, served: int) -> list[str]:
    # Every node serves the same shared archive. Expect its backup entries
    # once, not once per response or node, and exclude ISOs and templates.
    notes = []
    mismatches = []
    for arm, stats in (("baseline", baseline), ("candidate", candidate)):
        archive = (stats or {}).get("pve_archive_inventory")
        by_content = archive.get("rows_by_content") if isinstance(archive, dict) else None
        expected = by_content.get("backup") if isinstance(by_content, dict) else None
        if type(expected) is not int or expected <= 0:
            notes.append(f"PVE storage backups: {arm} has no positive shared-archive backup count to verify its readback.")
        elif served != expected:
            mismatches.append((arm, expected))
    if len(mismatches) == 2 and mismatches[0][1] == mismatches[1][1]:
        notes.append(f"PVE storage backups: both builds served {served} rows, "
                     f"but each shared archive contains {mismatches[0][1]} backup rows.")
    else:
        for arm, expected in mismatches:
            notes.append(f"PVE storage backups: {arm} served {served} rows from a shared archive "
                         f"with {expected} backup rows.")
    return notes


def backup_inventory_limits(baseline: dict | None, candidate: dict | None) -> list[str]:
    notes = []
    for source, label in (("pve", "PVE storage backups"), ("pbs", "PBS snapshots")):
        base_read = backup_readback(baseline, source)
        cand_read = backup_readback(candidate, source)
        base = observed_backup_count(base_read)
        cand = observed_backup_count(cand_read)
        if base is None or cand is None:
            notes.append(f"{label}: no comparable readback "
                         f"(baseline: {backup_rows(baseline, source)}; candidate: {backup_rows(candidate, source)}).")
        elif base != cand:
            notes.append(f"{label}: served row counts differ (baseline: {base}; candidate: {cand}).")
        elif base == 0:
            notes.append(f"{label}: both reads succeeded but served zero rows from the populated fixture.")
        elif source == "pve":
            notes.extend(pve_archive_readback_limits(baseline, candidate, base))
        else:
            base_stores = observed_pbs_datastores(base_read, base)
            cand_stores = observed_pbs_datastores(cand_read, cand)
            if base_stores is None or cand_stores is None:
                notes.append(f"{label}: no comparable per-datastore readback; equal totals are not enough.")
            else:
                changed = sum(base_stores.get(key) != cand_stores.get(key) for key in base_stores.keys() | cand_stores.keys())
                if changed:
                    notes.append(f"{label}: served row counts differ across {changed} instance/datastore pairs "
                                 f"despite equal totals ({base} each).")
                else:
                    # Matching readbacks can still share the same loss (or
                    # excess). Compare against each driver's configured
                    # fixture size, not against the other readback alone.
                    mismatches = []
                    for arm, stats in (("baseline", baseline), ("candidate", candidate)):
                        configured = (stats or {}).get("total_pbs_snapshots")
                        if type(configured) is int and configured > 0 and configured != base:
                            mismatches.append((arm, configured))
                    if len(mismatches) == 2 and mismatches[0][1] == mismatches[1][1]:
                        notes.append(f"{label}: both builds served {base} rows, "
                                     f"but each fixture configured {mismatches[0][1]} snapshots.")
                    else:
                        for arm, configured in mismatches:
                            notes.append(f"{label}: {arm} served {base} rows from a fixture "
                                         f"with {configured} configured snapshots.")
    return notes


def sampling_end_reached(stats: dict) -> str:
    reached = stats.get("sampling_end_reached")
    if type(reached) is not bool:
        return "n/a"
    return "yes" if reached else "no"


def pbs_snapshot_coverage(stats: dict) -> str:
    coverage = stats.get("pbs_snapshot_group_coverage")
    if coverage is None:
        return "n/a"
    stores = [store for instance in coverage.values() for store in instance.values()]
    served = sum(store["served_groups"] for store in stores)
    expected = sum(store["expected_groups"] for store in stores)
    return f"{served}/{expected}"


def pve_steady_poll_sightings(stats: dict) -> str:
    coverage = stats.get("pve_steady_poll_sightings")
    if coverage is None:
        return "n/a"
    return (
        f"{coverage['guests_with_sightings']}/{stats['guests']} sighted; "
        f"{len(coverage['guests_over_limit'])} with a gap over {coverage['limit_s']} s; "
        f"longest {coverage['longest_gap_ms'] / 1000:g} s in {coverage['window_s']} s"
    )


def alert_steady_evaluations(stats: dict) -> str:
    coverage = stats.get("alert_steady_evaluations")
    if coverage is None:
        return "n/a"
    return (
        f"{coverage['evaluations']} for {stats.get('alert_canary') or 'n/a'} "
        f"(distinct values: {coverage['distinct_values']}); "
        f"longest gap {coverage['longest_gap_ms'] / 1000:g} s in {coverage['window_s']} s"
    )


def pve_archive_entries(stats: dict) -> str:
    archive = stats.get("pve_archive_inventory")
    if archive is None:
        return "n/a"
    rows = archive["rows_by_content"]
    return (f"{rows.get('backup', 0)} backups, {rows.get('iso', 0)} ISOs, "
            f"{rows.get('vztmpl', 0)} templates ({archive['body_bytes']} bytes)")


def pve_archive_responses(stats: dict) -> str:
    archive = stats.get("pve_archive_inventory")
    if archive is None:
        return "n/a"
    return ", ".join(
        f"{node} {row['responses']}/{row['steady_responses'] if row['steady_responses'] is not None else 'n/a'}"
        for node, row in sorted(archive["nodes"].items())
    )


def pbs_datastore_rows(stats: dict | None, window_s: int) -> dict[tuple[str, str], dict]:
    coverage = (stats or {}).get("pbs_steady_datastore_status")
    if not coverage or coverage["window_s"] != window_s:
        return {}
    return {(instance, store): row for instance, stores in coverage["datastores"].items()
            for store, row in stores.items()}


def pbs_steady_datastore_status(stats: dict, window_s: int) -> str:
    stores = pbs_datastore_rows(stats, window_s).values()
    if not stores:
        return "n/a"
    seen = sum(store["responses"] > 0 for store in stores)
    longest = max(store["longest_gap_ms"] for store in stores) / 1000
    return f"{seen}/{len(stores)} with a response; longest gap {longest:g} s in {window_s} s"


def pbs_status_window_lines(baseline: dict | None, candidate: dict | None, window_s: int) -> list[str]:
    base = pbs_datastore_rows(baseline, window_s)
    cand = pbs_datastore_rows(candidate, window_s)
    lines = ["", f"**PBS datastore status responses in the {window_s} s RSS window**", ""]
    if not base and not cand:
        return [*lines, "No same-window datastore status evidence is available."]
    lines += [
        "| PBS datastore | Baseline responses | Candidate responses | Baseline longest gap | Candidate longest gap |",
        "|---|---:|---:|---:|---:|",
    ]
    for instance, store in sorted(base.keys() | cand.keys()):
        rows = [side.get((instance, store)) for side in (base, cand)]
        counts = [str(row["responses"]) if row is not None else "n/a" for row in rows]
        gaps = [f"{row['longest_gap_ms'] / 1000:g} s" if row is not None else "n/a" for row in rows]
        lines.append(f"| {instance}/{store} | {' | '.join(counts + gaps)} |")
    lines += [
        "",
        "Advancing fixture usage values observed in Pulse's dashboard state in the same RSS window. "
        "Gaps include both window edges. Replayed values do not count again; `n/a` means unmeasured.",
        "",
        "| PBS datastore | Baseline applied values | Candidate applied values | Baseline gap | Candidate gap |",
        "|---|---:|---:|---:|---:|",
    ]
    for key in sorted(base.keys() | cand.keys()):
        rows = [side.get(key, {}) for side in (base, cand)]
        values = [str(row.get("applied_used_values", "n/a")) for row in rows]
        gaps = [row.get("longest_applied_gap_ms") for row in rows]
        times = [f"{gap / 1000:g} s" if type(gap) is int and 0 <= gap <= window_s * 1000 else "n/a"
                 for gap in gaps]
        lines.append(f"| {'/'.join(key)} | {' | '.join(values + times)} |")
    return lines


def pbs_steady_snapshot_listings(
    stats: dict | None, window_s: int,
) -> dict[tuple[str, str], tuple[int, int, int | None]]:
    coverage = (stats or {}).get("pbs_steady_snapshot_group_coverage")
    if not isinstance(coverage, dict) or coverage.get("window_s") != window_s:
        return {}
    datastores = coverage.get("datastores")
    if not isinstance(datastores, dict):
        return {}
    counts = {}
    for instance, stores in datastores.items():
        if not isinstance(stores, dict):
            continue
        for store, row in stores.items():
            if not isinstance(row, dict):
                continue
            served, expected = row.get("served_groups"), row.get("expected_groups")
            if type(served) is int and type(expected) is int and 0 <= served <= expected:
                responses = row.get("completed_responses")
                if (type(responses) is not int or responses < served
                        or (served == 0 and responses != 0)):
                    responses = None
                counts[instance, store] = (served, expected, responses)
    return counts


def pbs_snapshot_window_report(
    baseline: dict | None, candidate: dict | None, window_s: int,
) -> tuple[list[str], list[str]]:
    base = pbs_steady_snapshot_listings(baseline, window_s)
    cand = pbs_steady_snapshot_listings(candidate, window_s)
    lines = ["", f"**PBS snapshot groups served/configured in the {window_s} s RSS window**", ""]
    if not base and not cand:
        limit = "No same-window snapshot-listing evidence is available."
        return [*lines, limit], [limit]

    lines += [
        "Each group counts once per datastore after a nonempty fixture response completes. "
        "Completed response counts include repeats of the same group. "
        "This is not a freshness check. "
        "Zero means no matching listing completed in the window, not a backup failure; "
        "Pulse may use cached data. `n/a` means evidence was unavailable.",
        "",
        "| PBS datastore | Baseline groups | Candidate groups | Baseline responses | Candidate responses |",
        "|---|---:|---:|---:|---:|",
    ]
    groups_differ = responses_differ = False
    for instance, store in sorted(base.keys() | cand.keys()):
        rows = [side.get((instance, store)) for side in (base, cand)]
        group_counts = [row[:2] if row is not None else None for row in rows]
        groups = [f"{count[0]}/{count[1]}" if count is not None else "n/a" for count in group_counts]
        responses = [row[2] if row is not None else None for row in rows]
        counts = [str(count) if count is not None else "n/a" for count in responses]
        lines.append(f"| {instance}/{store} | {' | '.join(groups + counts)} |")
        groups_differ |= group_counts[0] != group_counts[1]
        responses_differ |= None not in responses and responses[0] != responses[1]
    limits = []
    for differs, heading, explanation in (
        (groups_differ, "PBS snapshot-listing evidence differs between builds.",
         "These observations do not establish equivalent backup-listing work for an RSS comparison."),
        (responses_differ, "PBS completed snapshot response counts differ between builds.",
         "Matching group counts do not establish equivalent backup-listing traffic."),
    ):
        if differs:
            lines += ["", f"**{heading}** {explanation}"]
            limits.append(f"{heading} {explanation}")
    return lines, limits


def proxmox_polling_limits(label: str, stats: dict | None, window_s: int) -> list[str]:
    if not stats:
        return [f"{label}: PVE/PBS polling evidence is unavailable."]

    notes = []
    pve = stats.get("pve_steady_poll_sightings")
    if pve is None or pve["window_s"] != window_s:
        notes.append(f"{label}: PVE guest sightings are unavailable for the RSS window.")
    elif pve["guests_with_sightings"] != stats["guests"] or pve["guests_over_limit"]:
        notes.append(f"{label}: PVE guest sightings were missing or exceeded the {pve['limit_s']} s gap limit.")

    # Recorded by drivers that hold a guest past its memory trigger.
    if "alert_steady_evaluations" in stats:
        alerts = stats["alert_steady_evaluations"]
        if alerts is None or alerts["window_s"] != window_s:
            notes.append(f"{label}: Memory alert evaluation evidence is unavailable for the RSS window.")
        elif not alerts["complete"]:
            notes.append(f"{label}: The open memory alert for {stats.get('alert_canary')} was not re-evaluated "
                         f"with changing values within {alerts['limit_s']} s throughout the RSS window.")

    archive = stats.get("pve_archive_inventory")
    if archive is None or archive["window_s"] != window_s or not archive["nodes"]:
        notes.append(f"{label}: PVE archive response evidence is unavailable for the RSS window.")
    else:
        silent_nodes = [node for node, row in sorted(archive["nodes"].items()) if row["steady_responses"] == 0]
        if silent_nodes:
            notes.append(f"{label}: PVE archive inventory had no completed full response in the RSS window on "
                         f"{', '.join(silent_nodes)}.")

    if stats["pbs_instances"] > 0:
        stores = pbs_datastore_rows(stats, window_s)
        if not stores:
            notes.append(f"{label}: PBS datastore status evidence is unavailable for the RSS window.")
        else:
            silent = sum(store["responses"] == 0 for store in stores.values())
            if silent:
                notes.append(f"{label}: {silent} of {len(stores)} PBS datastores had no status response in the RSS window.")
            # A late response or several clustered completions can make all
            # stores look covered even when much of the RSS window was quiet.
            # This is an observation limit, not a PBS poll interval or gate.
            for (instance, store), observation in sorted(stores.items()):
                count, gap_ms = observation["responses"], observation["longest_gap_ms"]
                if count == 1:
                    notes.append(f"{label}: PBS datastore {instance}/{store} had only one status response "
                                 f"in the RSS window (longest gap {gap_ms / 1000:g} s).")
                elif count > 1 and 2 * gap_ms > window_s * 1000:
                    notes.append(f"{label}: PBS datastore {instance}/{store} had no status response for "
                                 f"{gap_ms / 1000:g} s, more than half of the {window_s} s RSS window.")
    return notes



def paired_polling_limits(baseline: dict | None, candidate: dict | None, window_s: int) -> list[str]:
    """Coverage on both sides does not mean they did the same amount of work."""
    notes = []
    base_archive = (baseline or {}).get("pve_archive_inventory")
    cand_archive = (candidate or {}).get("pve_archive_inventory")
    if base_archive and cand_archive:
        if base_archive["body_sha256"] != cand_archive["body_sha256"]:
            notes.append("The two PVE archive fixtures were configured with different response bodies.")
        if base_archive["window_s"] == cand_archive["window_s"] == window_s:
            base_nodes, cand_nodes = base_archive["nodes"], cand_archive["nodes"]
            if base_nodes and cand_nodes:
                if base_nodes.keys() != cand_nodes.keys():
                    notes.append("PVE archive response evidence covers different nodes in the RSS window.")
                elif any(base_nodes[node]["steady_responses"] != cand_nodes[node]["steady_responses"]
                         for node in base_nodes):
                    notes.append("PVE archive response counts differ by node in the RSS window.")

    base_stores = pbs_datastore_rows(baseline, window_s)
    cand_stores = pbs_datastore_rows(candidate, window_s)
    if base_stores and cand_stores:
        if base_stores.keys() != cand_stores.keys():
            notes.append("PBS datastore status evidence covers different datastores in the RSS window.")
        elif any(base_stores[key]["responses"] != cand_stores[key]["responses"] for key in base_stores):
            notes.append("PBS datastore status response counts differ between builds. "
                         "A count difference alone is not a poll failure.")
    return notes


def pbs_applied_status_limits(baseline: dict | None, candidate: dict | None, window_s: int) -> list[str]:
    notes = []
    observations = {}
    for label, stats in (("Baseline", baseline), ("Candidate", candidate)):
        if not stats or not stats["pbs_instances"]:
            continue
        stores = pbs_datastore_rows(stats, window_s)
        if not stores:
            notes.append(f"{label}: no same-window PBS datastore status evidence.")
            continue
        counts = observations[label] = {}
        for key, row in sorted(stores.items()):
            count = row.get("applied_used_values")
            name = "/".join(key)
            if type(count) is not int or not 0 <= count <= row["responses"]:
                notes.append(f"{label}: applied PBS usage evidence is unavailable for {name}.")
            else:
                counts[key] = count
                if count < 2:
                    notes.append(f"{label}: fewer than two applied PBS usage values for {name} ({count}).")
                    continue
                gap_ms = row.get("longest_applied_gap_ms")
                if type(gap_ms) is not int or not 0 <= gap_ms <= window_s * 1000:
                    notes.append(f"{label}: applied PBS usage timing is unavailable for {name}.")
                elif 2 * gap_ms > window_s * 1000:
                    notes.append(f"{label}: no advancing applied PBS usage for {name} for "
                                 f"{gap_ms / 1000:g} s, more than half of the {window_s} s RSS window.")
    base, cand = observations.get("Baseline", {}), observations.get("Candidate", {})
    if any(base[key] != cand[key] for key in base.keys() & cand.keys()):
        notes.append("Applied PBS usage value counts differ by datastore. A difference alone is not a poll failure.")
    return notes


def proxmox_report(
    baseline: dict | None, candidate: dict | None, window_s: int,
) -> tuple[list[str], list[str]]:
    shape = candidate or baseline
    if shape is None:
        return ["", "No Proxmox load statistics were written."], []
    lines = [
        "",
        "### Proxmox traffic",
        "",
        f"{shape['pve_nodes']} PVE nodes ({shape['guests']} guests) and {shape['pbs_instances']} PBS instances "
        f"({shape['total_pbs_snapshots']} total PBS snapshots across {shape['snapshots_per_group']} snapshots/group).",
        "",
        "PBS coverage counts distinct groups for which the fixture finished serving snapshots, "
        "not snapshots Pulse retained or displayed.",
        "PBS status gaps are measured per configured datastore, including the window edges. "
        "They are diagnostic only, not proof of backup reads or of Pulse accepting the response.",
        "PVE sighting gaps describe what the dashboard observed during steady RSS sampling. "
        "They are reported only; a gap does not identify where observation stopped.",
        "The PVE archive counts completed, unfiltered responses from the shared fixture, "
        "not proof that Pulse accepted or retained those archive rows. Steady counts use the RSS window.",
        "Backups API row counts are separate, one-time post-sample readbacks. "
        "The PBS readback also compares counts by instance and datastore. "
        "They do not establish backup freshness, restore success, or browser rendering.",
        "",
        "| | Baseline | Candidate |",
        "|---|---:|---:|",
    ]
    rows = (
        ("Reached end of planned sampling", sampling_end_reached),
        ("PVE API requests", lambda d: d["pve_requests"]),
        ("PVE guests observed in dashboard state", lambda d: d.get("pve_guests_observed", "n/a")),
        ("PVE guests with recent poll sightings at measurement end",
         lambda d: (f"{d['pve_guests_recent']}/{d['guests']} (last {d['pve_guest_freshness_window_s']} s)"
                    if "pve_guests_recent" in d else "n/a")),
        ("PVE guest poll sightings during steady RSS sampling", pve_steady_poll_sightings),
        ("Open memory alert evaluations during steady RSS sampling", alert_steady_evaluations),
        ("PVE archive entries per response", pve_archive_entries),
        ("PVE archive responses by node (all / steady)", pve_archive_responses),
        ("PBS API requests", lambda d: d["pbs_requests"]),
        ("PBS snapshot groups served/configured (whole run)", pbs_snapshot_coverage),
        ("PBS datastore status responses during steady RSS sampling", lambda d: pbs_steady_datastore_status(d, window_s)),
        ("Pulse Backups API: PVE storage backup rows", lambda d: backup_rows(d, "pve")),
        ("Pulse Backups API: PBS snapshot rows", lambda d: backup_rows(d, "pbs")),
        ("Dashboard connections", lambda d: d["dashboard"]["connects"]),
        ("Dashboard application messages", lambda d: d["dashboard"]["messages"]),
        ("Dashboard state messages", lambda d: d["dashboard"].get("state_messages", "n/a")),
        ("Dashboard state updates", lambda d: d["dashboard"].get("state_updates", "n/a")),
        ("Dashboard MiB received", lambda d: f"{d['dashboard']['bytes'] / MIB:.1f}"),
    )
    for label, value in rows:
        cells = [str(value(d)) if d else "n/a" for d in (baseline, candidate)]
        lines.append(f"| {label} | {cells[0]} | {cells[1]} |")
    if any(stats and stats["pbs_instances"] > 0 for stats in (baseline, candidate)):
        lines += pbs_status_window_lines(baseline, candidate, window_s)
        snapshot_lines, snapshot_limits = pbs_snapshot_window_report(baseline, candidate, window_s)
        return lines + snapshot_lines, snapshot_limits
    return lines, []


def agent_lines(baseline: dict | None, candidate: dict | None, window_s: int | None = None) -> list[str]:
    shape = candidate or baseline
    if shape is None:
        return ["", "No agent load statistics were written."]
    lines = [
        "",
        "### Agent traffic",
        "",
        f"{shape['agents']} agents report every {shape['interval_s']}s; {shape['docker_agents']} also send "
        f"Docker reports with {shape['containers_per_docker_agent']} containers each.",
        "",
        "| | Baseline | Candidate |",
        "|---|---:|---:|",
    ]
    rows = (
        ("Host reports accepted", lambda d: d["accepted"]["host"]),
        ("Docker reports accepted", lambda d: d["accepted"]["docker"]),
        ("Reports failed", lambda d: sum(d["failed"].values())),
        ("Host report p95 ms", lambda d: (d.get("latency") or {}).get("host", {}).get("p95_ms", "n/a")),
        ("Host report max ms", lambda d: (d.get("latency") or {}).get("host", {}).get("max_ms", "n/a")),
        ("Dashboard connections", lambda d: d["dashboard"]["connects"]),
        ("Dashboard application messages", lambda d: d["dashboard"]["messages"]),
        # Older driver output counted arbitrary frames; it proves no state traffic.
        ("Dashboard state messages", lambda d: d["dashboard"].get("state_messages", "n/a")),
        ("Dashboard state updates", lambda d: d["dashboard"].get("state_updates", "n/a")),
        ("Dashboard MiB received", lambda d: f"{d['dashboard']['bytes'] / MIB:.1f}"),
    )
    for label, value in rows:
        cells = [str(value(d)) if d else "n/a" for d in (baseline, candidate)]
        lines.append(f"| {label} | {cells[0]} | {cells[1]} |")
    if window_s is not None:
        lines += [
            "",
            f"**Agent traffic inside the planned {window_s} s RSS window**",
            "",
            "HTTP acceptance and applied state are observed separately. "
            "An applied state advance is an in-window increase in a matched host agent's own report time "
            "or its Docker counterpart's fixture container sighting, read from a live dashboard update.",
            "",
            "| | Baseline | Candidate |",
            "|---|---:|---:|",
        ]
        steady = [(d or {}).get("steady_traffic") or {} for d in (baseline, candidate)]
        steady = [d if d.get("window_s") == window_s else {} for d in steady]
        steady_rows = [
            ("Reached sampling end", lambda d: "yes" if d["end_reached"] else "no"),
            ("Dashboard state updates", lambda d: d["dashboard_state_updates"]),
        ]
        for label, value in steady_rows:
            cells = [str(value(d)) if d else "n/a" for d in steady]
            lines.append(f"| {label} | {cells[0]} | {cells[1]} |")
        for kind in ("host", "docker"):
            rows = [d.get("reports", {}).get(kind, {}) for d in steady]
            cells = [
                f"{row['agents_with_repeated_acceptance']}/{row['expected']} "
                f"({row['accepted']} acceptances)" if row else "n/a"
                for row in rows
            ]
            lines.append(f"| Agents with repeated {kind} report acceptance | {cells[0]} | {cells[1]} |")
            cells = [
                f"{row['agents_with_repeated_state_advances']}/{row['expected']}"
                if "agents_with_repeated_state_advances" in row else "n/a"
                for row in rows
            ]
            lines.append(f"| Agents with repeated {kind} state advances | {cells[0]} | {cells[1]} |")
    return lines


def agent_state_advance_report(
    baseline: dict | None, candidate: dict | None, window_s: int,
) -> tuple[list[str], list[str]]:
    def counts(stats: dict | None, kind: str) -> tuple[int, int, int | None] | None:
        steady = (stats or {}).get("steady_traffic") or {}
        if steady.get("window_s") != window_s or steady.get("end_reached") is not True:
            return None
        row = steady.get("reports", {}).get(kind, {})
        expected, total, fewest = (row.get(key) for key in (
            "expected", "observed_state_advances", "min_state_advances_per_agent",
        ))
        if type(expected) is not int or type(total) is not int or min(expected, total) < 0:
            return None
        if expected == 0:
            if total == 0 and "min_state_advances_per_agent" in row and fewest is None:
                return expected, total, None
            return None
        if type(fewest) is not int or fewest < 0 or fewest * expected > total:
            return None
        return expected, total, fewest

    lines, limits = [], []
    for kind in ("host", "docker"):
        base, cand = counts(baseline, kind), counts(candidate, kind)
        for index, label in ((1, f"Observed {kind} state advances"), (2, f"Fewest {kind} state advances per agent")):
            cells = [str(row[index]) if row is not None and row[index] is not None else "n/a"
                     for row in (base, cand)]
            lines.append(f"| {label} | {cells[0]} | {cells[1]} |")
        if base is None or cand is None:
            limits.append(f"{kind.capitalize()} state-advance counts are unavailable for at least one full RSS window.")
        elif base != cand:
            limits.append(f"{kind.capitalize()} stream count, total observed advances or per-agent minimum differed.")
    lines += ["", "These are dashboard observations, not a count of server applies: "
              "coalesced dashboard updates may hide intervening advances."]
    if limits:
        lines += ["", "**Agent traffic limits the comparison.** The RSS change does not establish memory use "
                  "under equivalent agent load.", "", *(f"- {limit}" for limit in limits)]
    return lines, limits


def read_runtime_heap(out: Path, label: str) -> dict[str, int] | None:
    """Return one build's runtime heap counters, or None if the read is unusable."""
    try:
        text = (out / f"memstats-{label}.txt").read_text(encoding="utf-8", errors="replace")
    except OSError:
        return None
    values: dict[str, int] = {}
    for match in re.finditer(r"^# (\w+) = (\d+)$", text, re.MULTILINE):
        values.setdefault(match.group(1), int(match.group(2)))
    if any(field not in values for field in MEMSTATS_FIELDS) or values["HeapReleased"] > values["HeapIdle"]:
        return None
    return {
        "next_gc_bytes": values["NextGC"],
        "heap_alloc_bytes": values["HeapAlloc"],
        "heap_idle_retained_bytes": values["HeapIdle"] - values["HeapReleased"],
        "total_alloc_bytes": values["TotalAlloc"],
        "num_gc": values["NumGC"],
    }


def runtime_heap_lines(baseline: dict[str, int] | None, candidate: dict[str, int] | None) -> list[str]:
    lines = [
        "",
        "### Go runtime heap counters",
        "",
        "One `runtime.MemStats` read per build, taken with the ordinary heap profile after sampling. "
        "It is a single read, not a steady-state median. A larger Go heap mapping with an unchanged "
        "GC heap goal is allocation churn or idle spans, not more live data.",
        "",
        "| | Unit | Baseline | Candidate | Change |",
        "|---|---|---:|---:|---:|",
    ]
    for key, label, unit in RUNTIME_HEAP_ROWS:
        scale = MIB if unit == "MiB" else 1
        base = None if baseline is None else baseline[key] / scale
        cand = None if candidate is None else candidate[key] / scale
        if unit == "count":
            change = "n/a" if base is None or cand is None else f"{int(cand - base):+d}"
            base_text = "n/a" if base is None else str(int(base))
            cand_text = "n/a" if cand is None else str(int(cand))
            lines.append(f"| {label} | {unit} | {base_text} | {cand_text} | {change} |")
        else:
            lines.append(f"| {label} | {unit} | {format_rate(base)} | {format_rate(cand)} | "
                         f"{format_change(base, cand)} |")
    return lines


def format_rate(value: float | None) -> str:
    return "n/a" if value is None else f"{value:.1f}"


def format_change(base: float | None, cand: float | None) -> str:
    if base is None or cand is None:
        return "n/a"
    change = cand - base
    return f"{0.0 if abs(change) < 0.05 else change:+.1f}"


def write_observation(out: Path, summary: str, result: dict) -> None:
    (out / "summary.md").write_text(summary, encoding="utf-8")
    (out / "result.json").write_text(json.dumps(result, indent=2) + "\n", encoding="utf-8")
    print(summary)


def read_child_wait_statuses(out: Path, label: str) -> dict[str, int | str]:
    try:
        data = json.loads((out / f"run-{label}-wait.json").read_text())
    except (OSError, ValueError):
        return {}
    if not isinstance(data, dict):
        return {}
    observed = {}
    for key in CHILD_WAIT_LABELS:
        status = data.get(key)
        if type(status) is int and 0 <= status <= 255:
            observed[key] = status
    # A multi-driver run names the driver whose status it reports.
    if data.get("driver") in LOAD_DRIVERS and any(key.startswith("driver_") for key in observed):
        observed["driver"] = data["driver"]
    return observed


def main(argv: list[str]) -> int:
    source = {}
    try:
        out_dir, duration_arg, interval_arg, *wait_args = argv[1:]
        if len(wait_args) == 5:
            tag, baseline_sha, candidate_sha = wait_args[2:]
            if not (re.fullmatch(r"v[0-9]+\.[0-9]+\.[0-9]+", tag)
                    and all(re.fullmatch(r"[0-9a-f]{40}", sha) for sha in (baseline_sha, candidate_sha))):
                raise ValueError
            source = {"sources": {
                "baseline": {"tag": tag, "sha": baseline_sha},
                "candidate": {"sha": candidate_sha},
            }}
            wait_args = wait_args[:2]
        duration, interval = int(duration_arg), int(interval_arg)
        wait_statuses = [int(arg) for arg in wait_args]
        if (min(duration, interval) <= 0 or len(wait_statuses) not in (0, 2)
                or any(not 0 <= status <= 255 for status in wait_statuses)):
            raise ValueError
    except ValueError:
        print(__doc__, file=sys.stderr)
        return 2
    out = Path(out_dir)
    tolerance = float(os.environ.get("PULSE_MEMORY_TOLERANCE_PCT", "15"))
    slack_kib = float(os.environ.get("PULSE_MEMORY_SLACK_MIB", "16")) * 1024
    gated = os.environ.get("PULSE_MEMORY_GATE", "1") != "0"
    write_tolerance = float(os.environ.get("PULSE_WRITE_TOLERANCE_PCT", "50"))
    write_slack = float(os.environ.get("PULSE_WRITE_SLACK_MIB_PER_DAY", "1000"))
    writes_gated = os.environ.get("PULSE_WRITE_GATE", "1") != "0"
    estate = read_estate(out)
    candidate_build = read_candidate_build(out)
    clk_tck = read_clk_tck(out)
    start = duration * 2 // 3
    max_gap = 2 * interval
    sampling = {"duration_s": duration, "interval_s": interval, "window_start_s": start, "max_gap_s": max_gap}
    windows = {}
    peaks = {}
    end_peaks = {}
    incomplete = []
    for label in ("baseline", "candidate"):
        peaks[label] = None
        try:
            points = read_sample_points(out / f"samples-{label}.tsv", duration)
            peaks[label] = last_process_peak(points)
            windows[label], sampling[label] = steady_window(points, start, duration, max_gap)
        except ValueError as exc:
            sampling[label] = {"error": str(exc)}
            incomplete.append(f"- {label.capitalize()}: {exc}.")
        end_peaks[label] = end_process_peak(out, label, duration, interval, peaks[label])
    failed_runs = {}
    for label, status in zip(("baseline", "candidate"), wait_statuses):
        if status == 0:
            continue
        observed = read_child_wait_statuses(out, label)
        failed_runs[label] = {"worker_wait_status": status, **observed}
        driver = observed.pop("driver", None)
        details = ", ".join(
            f"{driver + ' ' if driver and key.startswith('driver_') else ''}{CHILD_WAIT_LABELS[key]} {value}"
            for key, value in observed.items()
        )
        incomplete.append(
            f"- {label.capitalize()} run did not complete successfully "
            f"(worker wait status {status}; {details or 'no child wait status observed'})."
        )
    heading = [f"## Pulse memory: candidate against baseline ({estate} estate)"]
    if source:
        heading += ["", f"Baseline: `{tag}` at `{baseline_sha}`. Candidate: `{candidate_sha}`."]
    heading += candidate_build_lines(candidate_build, source)
    if candidate_build != "source":
        source = {**source, "candidate_build": candidate_build}
    uses_agents, uses_proxmox = estate in AGENT_ESTATES, estate in PROXMOX_ESTATES
    baseline_agents = read_agent_stats(out, "baseline") if uses_agents else None
    candidate_agents = read_agent_stats(out, "candidate") if uses_agents else None
    if uses_agents:
        agent_evidence = agent_lines(baseline_agents, candidate_agents, duration - start)
        advance_lines, agent_limits = agent_state_advance_report(baseline_agents, candidate_agents, duration - start)
        if baseline_agents is None and candidate_agents is None:
            agent_evidence += ["", "| | Baseline | Candidate |", "|---|---:|---:|"]
        agent_evidence += advance_lines
    baseline_proxmox = read_proxmox_stats(out, "baseline") if uses_proxmox else None
    candidate_proxmox = read_proxmox_stats(out, "candidate") if uses_proxmox else None
    if uses_proxmox:
        proxmox_lines, snapshot_limits = proxmox_report(baseline_proxmox, candidate_proxmox, duration - start)
    if incomplete:
        result = {"status": "incomplete", "estate": estate, "sampling": sampling,
                  "process_rss_high_water_observations": peaks,
                  "process_rss_end_observations": end_peaks, **source}
        peak_lines = [
            "", "**Partial process RSS peak observations (Linux `VmHWM`)**", "",
            "These are not cgroup peaks or stop causes. Do not compare them: the observation lengths may differ.",
            "",
        ]
        for label, peak in peaks.items():
            reading = "unavailable"
            if peak is not None:
                reading = f"{peak['rss_high_water_kib'] / 1024:.1f} MiB through its sample at {peak['elapsed_s']} s"
            peak_lines.append(f"- {label.capitalize()}: {reading}.")
            boundary = end_peaks[label]
            if boundary:
                peak_lines.append(
                    f"  Pre-profile end read: {boundary['rss_high_water_kib'] / 1024:.1f} MiB at "
                    f"{boundary['elapsed_s']} s."
                )
        if failed_runs:
            result["failed_runs"] = failed_runs
        load = []
        if uses_agents:
            result.update(baseline_agents=baseline_agents, candidate_agents=candidate_agents,
                          agent_comparison_limits=agent_limits)
            load += agent_evidence
        if uses_proxmox:
            result.update(baseline_proxmox=baseline_proxmox, candidate_proxmox=candidate_proxmox)
            load += ["", "**Traffic observations only:** fixture responses and dashboard sightings do not "
                     "establish an RSS comparison.",
                     *proxmox_lines]
        write_observation(out, "\n".join([
            *heading, "", f"**Incomplete measurement:** no comparison for the planned {start}–{duration} s window.",
            "", *incomplete, *peak_lines, *load, "",
        ]), result)
        return 1
    baseline_rows, candidate_rows = windows["baseline"], windows["candidate"]
    baseline = steady_state(baseline_rows)
    candidate = steady_state(candidate_rows)
    baseline_high_water = rss_high_water_kib(baseline_rows[-1])
    candidate_high_water = rss_high_water_kib(candidate_rows[-1])
    baseline_activity = activity(baseline_rows, clk_tck)
    candidate_activity = activity(candidate_rows, clk_tck)

    # The selected window requires valid VmRSS independently of smaps.
    growth = candidate["rss_kib"] - baseline["rss_kib"]
    growth_pct = 100 * growth / baseline["rss_kib"] if baseline["rss_kib"] else 0.0
    exceeded = growth > slack_kib and growth_pct > tolerance
    regressed = exceeded and gated
    writes_exceeded = write_budget_exceeded(
        baseline_activity["write_mib_per_day"], candidate_activity["write_mib_per_day"], write_tolerance, write_slack
    )
    writes_regressed = bool(writes_exceeded) and writes_gated

    lines = [
        *heading,
        "",
        f"Steady state is the median over the planned {start}–{duration} s window, on {ESTATES.get(estate, estate)}.",
        f"RSS samples in that window: {len(baseline_rows)} baseline, {len(candidate_rows)} candidate.",
        "",
        "| | Baseline MiB | Candidate MiB | Change |",
        "|---|---:|---:|---:|",
    ]
    for column in COLUMNS:
        base_kib, cand_kib = baseline[column], candidate[column]
        base = None if base_kib is None else base_kib / 1024
        cand = None if cand_kib is None else cand_kib / 1024
        lines.append(
            f"| {LABELS[column]} | {format_rate(base)} | {format_rate(cand)} | {format_change(base, cand)} |"
        )
    if any(baseline[column] is None or candidate[column] is None for column in COLUMNS[1:]):
        lines += ["", "Mapping breakdown is unavailable for at least one sample in that run's window. "
                  "The verdict uses the separately measured resident memory."]
    if uses_proxmox or (uses_agents and not gated):
        threshold = "past" if exceeded else "not past"
        verdict = (
            f"**Steady-state process RSS observation:** resident memory changed "
            f"{growth / 1024:+.1f} MiB ({growth_pct:+.1f}%), "
            f"{threshold} both {tolerance:g}% and {slack_kib / 1024:g} MiB of growth."
        )
        if not gated:
            verdict += " Reported only: this estate does not gate."
    elif exceeded:
        verdict = (
            f"**Steady-state RSS regression:** resident memory grew "
            f"{growth / 1024:+.1f} MiB ({growth_pct:+.1f}%), "
            f"past both {tolerance:g}% and {slack_kib / 1024:g} MiB."
        )
        if not gated:
            verdict += " Reported only: this estate does not gate."
    else:
        verdict = f"No steady-state RSS regression: resident memory changed {growth / 1024:+.1f} MiB ({growth_pct:+.1f}%)."
    lines += ["", verdict]
    comparison = {}
    if uses_agents:
        comparison["agent_comparison_limits"] = agent_limits
    if uses_proxmox:
        polling_limits = (proxmox_polling_limits("Baseline", baseline_proxmox, duration - start)
                          + proxmox_polling_limits("Candidate", candidate_proxmox, duration - start))
        polling_limits += paired_polling_limits(baseline_proxmox, candidate_proxmox, duration - start)
        inventory_limits = backup_inventory_limits(baseline_proxmox, candidate_proxmox)
        applied_limits = pbs_applied_status_limits(baseline_proxmox, candidate_proxmox, duration - start)
        comparison["proxmox_comparison_limits"] = {
            "steady_polling": polling_limits,
            "steady_pbs_snapshot_listings": snapshot_limits,
            "post_sample_backups_inventory": inventory_limits,
            "steady_pbs_applied_status": applied_limits,
        }
        if polling_limits:
            lines += ["", "**Polling evidence limits the comparison.** "
                      "This RSS change does not establish memory use under equivalent polling.", "",
                      *(f"- {reason}" for reason in polling_limits)]
        if inventory_limits:
            lines += ["", "**Backups inventory limits the comparison.** "
                      "The RSS observation does not establish memory use with comparable populated Backups inventories.", "",
                      *(f"- {reason}" for reason in inventory_limits)]
        if applied_limits:
            lines += ["", "**Applied PBS status evidence limits the comparison.** "
                      "Completed responses alone do not establish advancing applied usage throughout the RSS window.", "",
                      *(f"- {reason}" for reason in applied_limits)]

    baseline_peak_mib = baseline_high_water / 1024 if baseline_high_water is not None else None
    candidate_peak_mib = candidate_high_water / 1024 if candidate_high_water is not None else None
    lines += [
        "",
        "### Peak process memory",
        "",
        "Linux `VmHWM` through the last sample can include peaks between samples. "
        "It does not measure cgroup usage or affect the steady-state verdict.",
        "",
        "| | Baseline MiB | Candidate MiB | Change |",
        "|---|---:|---:|---:|",
        f"| Process RSS high-water mark | {format_rate(baseline_peak_mib)} | "
        f"{format_rate(candidate_peak_mib)} | {format_change(baseline_peak_mib, candidate_peak_mib)} |",
    ]
    lines += ["", "**Pre-profile end read (separate from the regular sampling window):**",
              "", "| Build | Observed peak |", "|---|---:|"]
    for label, peak in end_peaks.items():
        reading = "unavailable" if peak is None else (
            f"{peak['rss_high_water_kib'] / 1024:.1f} MiB at {peak['elapsed_s']} s"
        )
        lines.append(f"| {label.capitalize()} | {reading} |")
    lines += [
        "",
        "### CPU and process writes",
        "",
        "Rates over the same final third; writes are extrapolated to a day. Only disk writes have a budget.",
        "",
        "| | Unit | Baseline | Candidate | Change |",
        "|---|---|---:|---:|---:|",
    ]
    for key, (label, unit) in ACTIVITY_LABELS.items():
        base, cand = baseline_activity[key], candidate_activity[key]
        lines.append(f"| {label} | {unit} | {format_rate(base)} | {format_rate(cand)} | {format_change(base, cand)} |")
    budget = f"{write_tolerance:g}% and {write_slack:g} MiB/day more than the baseline"
    if writes_exceeded is None:
        lines += ["", "Disk write budget not checked: at least one build has no I/O accounting for the window."]
    elif writes_exceeded:
        lines += ["", f"**Disk write regression:** the candidate writes more than both {budget}."
                  + ("" if writes_gated else " Reported only: this run does not gate writes.")]
    else:
        lines += ["", f"Disk writes are within budget: not past both {budget}."]
    runtime_heap = {label: read_runtime_heap(out, label) for label in ("baseline", "candidate")}
    lines += runtime_heap_lines(runtime_heap["baseline"], runtime_heap["candidate"])
    if uses_agents:
        lines += agent_evidence
    if uses_proxmox:
        lines += proxmox_lines
    growth_file = out / "heap-growth.txt"
    if growth_file.exists() and growth_file.stat().st_size:
        top = growth_file.read_text().splitlines()[:30]
        lines += ["", "Heap growth by function (candidate minus baseline, in-use space):", "", "```", *top, "```"]
    if uses_agents:
        lines += [
            "",
            "Agent profiles after driver shutdown and forced GC (candidate minus baseline).",
            "Compare surviving bytes with lifetime allocations, including startup and profiling.",
            "Both are sampled estimates, not RSS or proof of a leak.",
        ]
        for index, title in (("inuse_space", "Surviving bytes"), ("alloc_space", "Lifetime allocations")):
            report = out / f"collected-{index}.txt"
            if report.exists() and report.stat().st_size:
                lines += ["", title + ":", "", "```", *report.read_text().splitlines(), "```"]
            else:
                lines += ["", title + ": unavailable."]
    if estate == "mock":
        lines += [
            "",
            "Mock mode keeps its own fixtures in the heap, so check the growth list for `internal/mock` before",
            "attributing a change to production code.",
        ]
    write_observation(out, "\n".join(lines) + "\n", {
        "status": "measured",
        "sampling": sampling,
        "baseline": baseline,
        "candidate": candidate,
        "baseline_rss_high_water_kib": baseline_high_water,
        "candidate_rss_high_water_kib": candidate_high_water,
        "process_rss_end_observations": end_peaks,
        "baseline_activity": baseline_activity,
        "candidate_activity": candidate_activity,
        "runtime_heap": runtime_heap,
        "clk_tck": clk_tck,
        "estate": estate,
        "baseline_agents": baseline_agents,
        "candidate_agents": candidate_agents,
        "baseline_proxmox": baseline_proxmox,
        "candidate_proxmox": candidate_proxmox,
        "gated": gated,
        "exceeded": exceeded,
        "rss_growth_kib": growth,
        "rss_growth_pct": growth_pct,
        "tolerance_pct": tolerance,
        "slack_kib": slack_kib,
        "regressed": regressed,
        "writes_gated": writes_gated,
        "writes_exceeded": writes_exceeded,
        "write_tolerance_pct": write_tolerance,
        "write_slack_mib_per_day": write_slack,
        "writes_regressed": writes_regressed,
        **comparison,
        **source,
    })
    return 1 if regressed or writes_regressed else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
