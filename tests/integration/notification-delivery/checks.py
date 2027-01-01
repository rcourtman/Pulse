"""Assertions shared by the real-server delivery scenarios."""

import re
import time
from collections import Counter

from pulse import wait
from receivers import require


def channel(e):
    family = e["type"].removesuffix("_resolved")
    return (e.get("destinationId") or "").split("local-")[-1] if family == "webhook" else family


def counts(p, marker="", accepted=True):
    return {c: p.lab.count(c, marker, accepted) for c in p.channels}


def check_delivery_records(entries, records):
    """Compare independent wire evidence with all successful queued sends."""
    require(all(r["valid"] for r in records), "invalid payload")
    accepted = Counter(r["channel"] for r in records if r["accepted"] and not r.get("test"))
    confirmed = Counter(channel(e) for e in entries if e["success"])
    require(
        accepted == confirmed,
        f"wire only: {accepted - confirmed}, audit only: {confirmed - accepted}",
    )
    # Each synthetic machine in a case has at most one reportable incident,
    # even if it was posted repeatedly, grouped, split, or replayed on restart.
    members = Counter(
        (channel(e), e["type"], key)
        for e in entries
        if e["success"]
        for key in e["alertIds"]
        if key.startswith("agent:")
    )
    repeats = [key for key, n in members.items() if n > 1]
    require(not repeats, f"repeated incident members: {repeats}")


def check_batch_visibility(records, channels, targets):
    """Every member in this phase has a name or a place in the omitted count."""
    expected = set(targets)
    for ch in channels:
        seen = set()
        omitted = 0
        for row in records:
            if row["channel"] != ch or not row["accepted"]:
                continue
            named = set(re.findall(r"batch-\d{3}", row["text"]))
            require(named <= expected, f"{ch} extra members {named - expected}")
            require(not seen & named, f"{ch} repeated members {seen & named}")
            seen.update(named)
            # Some services include both a text fallback and rich blocks.
            counts = set(re.findall(r"(\d+) more not shown", row["text"]))
            require(len(counts) <= 1, f"{ch} conflicting omitted counts: {counts}")
            if counts:
                omitted += int(counts.pop())
        require(
            len(seen) + omitted == len(expected),
            f"{ch} named {len(seen)} and counted {omitted} more of {len(expected)}",
        )


def check_pushover_interval(records, marker):
    firing = f"agent:{marker}::metric-threshold:cpu:alert"
    attempts = [r["at"] for r in records if r["channel"] == "pushover" and r["eventId"] == firing]
    require(len(attempts) == 2, f"expected two Pushover attempts for {marker}, got {len(attempts)}")
    gap = round(attempts[1] - attempts[0], 3)
    require(gap >= 5, f"Pushover retried {marker} after {gap:.3f} seconds")


def observed(p, marker="", n=1, timeout=22, channels=None):
    chans = channels or p.channels
    try:
        wait(
            lambda: all(p.lab.count(c, marker) >= n for c in chans),
            timeout,
            f"{n} acceptances for {marker} at {chans}",
        )
    except AssertionError:
        print("acceptances", counts(p, marker), "attempts", counts(p, marker, False))
        print(
            "audit",
            [
                (channel(e), e["outcome"], e.get("failureClass"), e.get("errorMessage", "")[:110])
                for e in p.audit()[:12]
            ],
        )
        raise


def exact(p, marker="", n=1, channels=None):
    wrong = {
        c: p.lab.count(c, marker) for c in (channels or p.channels) if p.lab.count(c, marker) != n
    }
    require(not wrong, f"expected {n} x {marker}, got {wrong}")
    require(all(r["valid"] for r in p.lab.records), "invalid payload")


def quiet(p, seconds=5.6, timeout=30):
    time.sleep(seconds)

    def settled():
        state = p.api("/notifications/health")["queue"]
        return not state["pending"] and not state["sending"] and not state["settlement_pending"]

    try:
        wait(
            settled,
            timeout,
            "pending deliveries and grouped health recoveries to settle",
            interval=0.5,
        )
    except AssertionError:
        print("unsettled rows", p.api("/notifications/health")["queue"], flush=True)
        raise
