"""Behavior under policy combinations, grouping, restarts and provider faults."""

import datetime as dt
import json
import time
from collections import Counter

from checks import channel, check_batch_visibility, check_pushover_interval, exact, observed, quiet
from pulse import ALL, now, wait
from receivers import require


def occurrences(p, phase="alert"):
    result = {ch: Counter() for ch in p.channels}
    for row in p.audit():
        if not row["success"] or row["type"].endswith("_resolved") != (phase == "resolved"):
            continue
        result[channel(row)].update(row["alertIds"])
    return result


def per_alert(p, targets, phase="alert", timeout=35):
    expected = Counter(f"agent:{t}::metric-threshold:cpu" for t in targets)
    wait(
        lambda: all(sum(s.values()) >= len(expected) for s in occurrences(p, phase).values()),
        timeout,
        f"every {phase} member at all receivers",
    )
    for ch, actual in occurrences(p, phase).items():
        require(
            actual == expected,
            f"{ch} {phase} diff missing={expected - actual} extra={actual - expected}",
        )


def grouped(p, count=4, restart=None, long_names=False):
    window = 12 if long_names or restart else 7
    p.configure(grouping=window)
    p.destinations()
    cpu = 81 if restart == "graceful" else 96
    targets = [f"batch-{i:03d}" for i in range(count)]
    names = {}
    began = time.monotonic() - p.lab.start
    for i, t in enumerate(targets):
        name = t if count == 4 else t + '-R&D_"abc" <ops> [rack]* Ω 🔧'
        if i == 0 and count == 4 and not restart:
            # Leave the other three names short. One long resource must
            # not push the whole group's readings out of the email.
            name = t + "-" + ("m" * 237) + ".node"
        if long_names:
            # The agent correctly refuses a hostname over 256 bytes. Make a
            # large real message by grouping many valid, multibyte names.
            name = t + "-" + ("中文🔋_abc<&> " * 13).strip()
            require(len(name.encode()) <= 256, "invalid long-name fixture")
        names[t] = name
        p.report(t, cpu, name)
        if i % 5 == 0:
            p.report(t, cpu, name)
    if restart:
        # Reading full delivery history can itself outlast the grouping
        # window. Capture just the original occurrences before interrupting.
        time.sleep(1)
        active = p.api("/alerts/active")
        starts = {a["id"]: a["startTime"] for a in active}
        require(len(starts) == len(targets), "missing buffered alert")
        if restart == "graceful":
            levels = {a["resourceName"]: a["level"] for a in active}
            require(levels == dict.fromkeys(targets, "warning"), f"expected warnings: {levels}")
        p.note("buffered", starts=starts, window=window, began=began)
        require(time.monotonic() - p.lab.start < began + window, "missed interruption window")
        require(not p.lab.records, "sent before the interruption")
        p.stop(hard=restart == "kill")
        require(not p.lab.records, "unexpected delivery during shutdown")
        p.start()
    per_alert(p, targets, timeout=95)
    p.snapshot("grouped")
    firing_count = len(p.lab.records)
    if restart:
        require(min(r["at"] for r in p.lab.records) >= began + window, "early grouped send")
        group = next(r for r in p.lab.records if r["channel"] == "generic" and r["accepted"])
        members = json.loads(group["text"])["alerts"]
        restored = {a["id"]: a["startTime"] for a in members}
        require(restored == starts, f"changed occurrences after restart: {restored}")
        for t in targets:
            p.report(t, cpu, names[t])
    if long_names:
        largest = max(r["bytes"] for r in p.lab.records if r["channel"] == "generic")
        require(largest >= 8192, f"expected a large actual payload, saw {largest} bytes")
    if count == 4:
        exact(p, "", 1)
        for t in targets:
            exact(p, t, 1)
    for t in targets:
        p.report(t, 12, names[t])
    per_alert(p, targets, "resolved", timeout=100)
    quiet(p)
    per_alert(p, targets)
    per_alert(p, targets, "resolved")
    require(all(r["valid"] for r in p.lab.records), "invalid grouped payload")
    for c in p.channels:
        sent = sum(e["success"] and channel(e) == c for e in p.audit())
        require(sent == p.lab.count(c), f"{c} got {p.lab.count(c)} but {sent} logged")
    if count == 4:
        exact(p, "", 2)
    p.browser("group", detail=restart or long_names)
    check_batch_visibility(p.lab.records[:firing_count], p.channels, targets)
    check_batch_visibility(p.lab.records[firing_count:], p.channels, targets)


def mixed_storm(p):
    """A blocked receiver, a bad group member and a fresh alert overlap."""
    p.configure(grouping=5)
    p.destinations()
    targets = [f"surge-{i:03d}" for i in range(32)]
    bad = targets[13]
    p.lab.mode["generic"] = lambda text: 400 if bad in text else "ok"
    p.lab.mode["ntfy"] = ["timeout"]
    for t in targets:
        p.report(t)
    wait(lambda: p.lab.count("ntfy", accepted=False), 18, "blocked storm receiver")
    p.report("during-surge")
    good = [c for c in p.channels if c != "ntfy"]
    observed(p, "during-surge", channels=good, timeout=16)
    observed(p, "during-surge", timeout=55)
    # Only the isolated children may still be waiting for the next
    # one-minute webhook window. The fresh alert has already arrived.
    quiet(p, timeout=75)
    before = p.snapshot("isolation")
    latest = [
        e for e in before["entries"] if e["outcome"] == "dead_letter" and channel(e) == "generic"
    ]
    require(
        len(latest) == 1 and latest[0]["alertIds"] == [f"agent:{bad}::metric-threshold:cpu"],
        f"expected one isolated failure, found {latest}",
    )
    for t in targets:
        exact(p, t, 0 if t == bad else 1, ["generic"])
        exact(p, t, 1, ["control"])
    exact(p, "during-surge")
    p.browser("isolated-storm")
    p.lab.mode.clear()
    p.api("/notifications/terminal-failures/retry", "POST", {})
    observed(p, bad, channels=["generic"])
    quiet(p)
    for t in targets:
        exact(p, t, 1, ["generic"])
    for ch, sent in occurrences(p).items():
        actual = Counter({key: n for key, n in sent.items() if key.startswith("agent:")})
        expected = Counter(f"agent:{t}::metric-threshold:cpu" for t in [*targets, "during-surge"])
        require(
            actual == expected,
            f"wrong storm members at {ch}: {actual - expected}, {expected - actual}",
        )
    p.browser("storm-repaired")


def poison(p, resolution=False):
    p.configure(grouping=4)
    p.destinations()
    targets = ["member-alpha", "member-toxic", "member-delta", "member-zulu"]

    def contaminate():
        for c in ALL:

            def reject(text, c=c):
                if "member-toxic" in text:
                    return 552 if c == "email" else 413 if c == "apprise" else 400
                return "ok"

            p.lab.mode[c] = reject

    if not resolution:
        contaminate()
    for t in targets:
        p.report(t)
    if resolution:
        per_alert(p, targets)
        contaminate()
        for t in targets:
            p.report(t, 12)
    control = 2 if resolution else 1
    observed(p, "member-toxic", n=control, channels=["control"])
    wait(
        lambda: len([r for r in p.audit() if r["outcome"] == "dead_letter"]) >= 9,
        50,
        "terminal refusals",
    )
    quiet(p)
    state = p.snapshot("isolated")
    p.browser("isolated")
    defects = []
    for c in ALL:
        for name in targets:
            expected = control - int(name == "member-toxic")
            if p.lab.count(c, name) != expected:
                defects.append((c, name, p.lab.count(c, name), expected))
        bad = [
            r
            for r in state["entries"]
            if r["outcome"] == "dead_letter"
            and channel(r) == c
            and any("member-" in key for key in r["alertIds"])
        ]
        if len(bad) != 1 or bad[0]["alertCount"] != 1:
            defects.append((c, "dead_letters", [r["alertCount"] for r in bad]))
    p.lab.mode.clear()
    p.api("/notifications/terminal-failures/retry", "POST", {})
    observed(p, "member-toxic", n=control, timeout=80)
    quiet(p)
    for t in targets:
        exact(p, t, control)
    p.browser("retried")
    require(not defects, f"Healthy siblings lost or refused as a group: {defects}")


def confirmed(p, marker, phase="alert"):
    key = f"agent:{marker}::metric-threshold:cpu"
    return all(items[key] == 1 for items in occurrences(p, phase).values())


def check_retry_identity(records, marker, peer, *, recovery=False):
    # Include requests the receiver discarded. The separate arrival check
    # counts physical acceptances even when two messages have the same ID.
    for ch, key in [("email", "messageId"), ("ntfy", "sequenceId")]:
        sends = [r for r in records if r["channel"] == ch]
        original = [r[key] for r in sends if marker in r["text"]]
        require(len(original) == (3 if recovery else 2), f"unexpected {ch} attempts for {marker}")
        require(original[0] and original[0] == original[1], f"{ch} retry changed {key}")
        if recovery:
            require(original[2] and original[2] != original[0], f"recovery reused firing {key}")
        other = [r[key] for r in sends if peer in r["text"]]
        require(len(other) == 1 and other[0] and other[0] not in original, f"peer reused {key}")


def restart(p, hard, accepted=False):
    p.destinations()
    interrupted = ALL
    for c in interrupted:
        p.lab.mode[c] = ["accepted-hold" if accepted else "hold"] if hard else ["slow"]
    p.report("restart-target")
    wait(lambda: all(p.lab.count(c, accepted=False) for c in p.channels), 15, "in-flight sends")
    wait(
        lambda: occurrences(p)["control"]["agent:restart-target::metric-threshold:cpu"] == 1,
        8,
        "one confirmed control while all other requests are in flight",
    )
    p.snapshot("before-restart")
    require(all(p.lab.count(c) == int(accepted) for c in interrupted), "wrong interruption point")
    p.stop(hard=hard)
    p.lab.release.set()
    p.start()
    p.report("restart-target")
    observed(p, "restart-target")
    p.report("next-target")
    observed(p, "next-target")
    # The receiver may have acted before the crash. Never let its first
    # acceptance substitute for a recorded success after the restart.
    wait(lambda: confirmed(p, "restart-target"), 35, "durable firing after restart")
    p.snapshot("after-restart")
    p.report("restart-target", 12)
    observed(p, "restart-target", 2)
    quiet(p)
    p.browser("restarted")
    exact(p, "next-target")
    require(confirmed(p, "restart-target", "resolved"), "missing recovery after restart")
    if hard:
        check_retry_identity(p.lab.records, "restart-target", "next-target", recovery=True)
        check_pushover_interval(p.lab.records, "restart-target")
    exact(p, "restart-target", 2)


def slow_peer(p):
    p.destinations()
    p.lab.mode["generic"] = ["hold"]
    p.report("slow-first")
    wait(lambda: p.lab.count("generic", accepted=False), 10)
    start = time.monotonic()
    p.report("slow-next")
    good = [c for c in p.channels if c != "generic"]
    observed(p, "slow-next", channels=good, timeout=10)
    p.report("slow-next", 12)
    observed(p, "slow-next", 2, channels=good, timeout=10)
    require(time.monotonic() - start < 15, "one blocked receiver blocked fresh alert")
    p.lab.release.set()
    observed(p, "slow-first", timeout=40)
    quiet(p)
    exact(p, "slow-first")
    exact(p, "slow-next", 2, good)
    exact(p, "slow-next", 0, ["generic"])
    p.browser("isolation")


def recovery_in_flight(p):
    """The alert clears while the receiver is deciding on its original send."""
    p.destinations()
    delayed = ["generic", "telegram", "apprise", "email"]
    good = [c for c in p.channels if c not in delayed]
    for c in delayed:
        p.lab.mode[c] = ["delayed-ack"]
    p.report("fast-recovery")
    observed(p, "fast-recovery", timeout=6)
    try:
        p.report("fast-recovery", 12)
        p.report("other-while-waiting")
        observed(p, "fast-recovery", 2, channels=good, timeout=5)
        observed(p, "other-while-waiting", channels=good, timeout=5)
        exact(p, "fast-recovery", 1, delayed)
        p.snapshot("clear-before-ack")
    finally:
        p.lab.release.set()
    observed(p, "fast-recovery", 2)
    observed(p, "other-while-waiting")
    quiet(p)
    exact(p, "fast-recovery", 2)
    exact(p, "other-while-waiting")
    for c in p.channels:
        sends = [
            e
            for e in p.audit()
            if channel(e) == c
            and e["success"]
            and any("fast-recovery" in key for key in e["alertIds"])
        ]
        require(
            len(sends) == 2 and sum(e["type"].endswith("_resolved") for e in sends) == 1,
            f"firing or recovery missing for {c}",
        )
    p.browser("quick-recovery")


def echoed(p):
    p.destinations()
    for c in ("generic", "apprise", "gotify"):
        p.lab.mode[c] = ["echo"]
    p.report("echo-case", name="echo-case Webhook message delivery failed with error: rack power")
    observed(p, "echo-case")
    time.sleep(8)
    p.snapshot("verdict")
    p.browser("echo")
    exact(p, "echo-case")


def uncertain(p, mode="lost-ack"):
    # The same close is visible to Pulse whether the receiver has acted or
    # not. Measure both sides. Counting the audit alone hides a second copy.
    p.destinations()
    for c in ALL:
        if mode == "incomplete" and c == "email":
            continue
        p.lab.mode[c] = [mode]
    p.report("reply-lost")
    observed(p, "reply-lost", channels=["control"], timeout=8)
    wait(
        lambda: all(p.lab.count(c, "reply-lost", mode != "close") for c in ALL),
        8,
        "first requests",
    )
    exact(p, "reply-lost", 0 if mode == "close" else 1, ALL)
    p.snapshot("before-retry")
    p.report("still-works")
    observed(p, "still-works", timeout=12)
    p.browser("unconfirmed", detail=mode == "incomplete")
    observed(p, "reply-lost")
    quiet(p)
    p.snapshot("unconfirmed")
    p.browser("uncertain", detail=mode == "incomplete")
    exact(p, "still-works")
    require(confirmed(p, "reply-lost"), "missing recorded send after a lost reply")
    if mode == "incomplete":
        # The HTTP body ended early but these services returned a complete receipt.
        entries = p.audit()
        for c in ("ntfy", "gotify", "pushover", "telegram", "slack"):
            require(p.lab.count(c, "reply-lost", False) == 1, f"{c} retried a confirmed post")
            sends = [
                e
                for e in entries
                if channel(e) == c and "agent:reply-lost::metric-threshold:cpu" in e["alertIds"]
            ]
            require(
                len(sends) == 1 and sends[0]["success"] and sends[0]["attempts"] == 1,
                f"{c} missed a complete receipt",
            )
    else:
        check_retry_identity(p.lab.records, "reply-lost", "still-works")
        check_pushover_interval(p.lab.records, "reply-lost")
    exact(p, "reply-lost")


def retry_window(p):
    p.destinations()
    for c in ("generic", "discord", "apprise"):
        p.lab.mode[c] = [503 if c == "apprise" else 429]
    # Let another alert wake the worker just before the end of Retry-After.
    # The provider's minimum delay must not be shortened by second precision.
    time.sleep((0.65 - time.time()) % 1)
    p.report("first-limit")
    good = [c for c in p.channels if c not in p.lab.mode]
    observed(p, "first-limit", channels=good, timeout=6)
    wait(lambda: all(p.lab.count(c, "first-limit", False) for c in p.lab.mode), timeout=3)
    first = max(r["wall"] for r in p.lab.records if r["channel"] in p.lab.mode)
    p.snapshot("limited")
    time.sleep(max(0, int(first) + 8.06 - time.time()))
    p.report("during-limit")
    observed(p, "during-limit", timeout=12)
    observed(p, "first-limit", timeout=20)
    quiet(p)
    p.browser("limit")
    exact(p, "first-limit")
    exact(p, "during-limit")
    delays = {}
    for c in p.lab.mode:
        attempts = [r for r in p.lab.records if r["channel"] == c and "first-limit" in r["text"]]
        require(len(attempts) == 2, f"{c} wrong number of attempts")
        delays[c] = round(attempts[1]["wall"] - attempts[0]["wall"], 4)
    p.note("delays", requested=8, observed=delays)
    require(min(delays.values()) >= 8, f"Sent before Retry-After expired: {delays}")


def outage(p, duration):
    p.destinations("down")
    began = time.monotonic()
    p.report("long-outage")
    observed(p, "long-outage", channels=["control"], timeout=12)
    p.report("gone-before-replay")
    observed(p, "gone-before-replay", channels=["control"], timeout=12)
    wait(lambda: any(not e["success"] for e in p.audit()), 20, "first connection failure")
    p.report("gone-before-replay", 12)
    observed(p, "gone-before-replay", 2, channels=["control"])
    wait(
        lambda: (
            set(ALL)
            <= {
                channel(e)
                for e in p.audit()
                if not e["success"] and any("long-outage" in key for key in e["alertIds"])
            }
        ),
        80,
        "all nine receivers unreachable",
    )
    p.snapshot("offline")
    p.browser("offline")
    waiting = {
        60: "one-minute",
        900: "fifteen-minutes",
        2400: "exhausted",
        3600: "one-hour",
        5400: "ninety-minutes",
    }
    while True:
        elapsed = time.monotonic() - began
        if elapsed >= duration:
            break
        for at in list(waiting):
            if elapsed >= at:
                name = waiting.pop(at)
                state = p.snapshot(name)
                print(now().isoformat(), name, state["health"]["queue"], flush=True)
                if name in ("fifteen-minutes", "exhausted"):
                    p.browser(name)
        p.report("long-outage")
        p.report("gone-before-replay", 12)
        p.audit()
        time.sleep(min(30, max(0, duration - (time.monotonic() - began))))

    before = p.snapshot("before-return")
    require(
        all(r["channel"] == "control" for r in p.lab.records), "closed endpoint received a request"
    )
    exact(p, "long-outage", 1, ["control"])
    exact(p, "gone-before-replay", 2, ["control"])
    if duration >= 3600:
        exhausted = [
            e
            for e in before["entries"]
            if e["outcome"] == "dead_letter" and any("long-outage" in key for key in e["alertIds"])
        ]
        require(
            len(exhausted) == len(ALL) and {channel(e) for e in exhausted} == set(ALL),
            str(exhausted)[:400],
        )
        require(
            all(e["attempts"] == 8 and e["failureClass"] == "connectivity" for e in exhausted),
            "retry budget",
        )
        p.browser("unreachable", detail=True)
    p.lab.reconnect()
    p.note("restored", secondsOffline=time.monotonic() - began)
    p.report("after-outage")
    observed(p, "after-outage")
    observed(p, "long-outage", timeout=180)
    quiet(p)
    p.snapshot("replayed")
    p.browser("reconnected")
    p.report("long-outage", 12)
    p.report("after-outage", 12)
    for t in ("long-outage", "after-outage"):
        observed(p, t, 2)
    quiet(p)
    exact(p, "long-outage", 2)
    exact(p, "after-outage", 2)
    exact(p, "gone-before-replay", 0, ALL)
    exact(p, "gone-before-replay", 2, ["control"])
    require(
        not p.api("/notifications/health")["queue"]["attention_required"],
        "unresolved delivery warning",
    )
    if duration >= 3600:
        # Nine failed firings and a single warning for each receiver. A
        # second warning would consume another eight attempts per receiver
        # even if delivery receipts protected the live control from a copy.
        warning_id = "pulse-system-notification-delivery"
        warnings = [
            e
            for e in before["entries"]
            if warning_id in e["alertIds"] and e["outcome"] == "dead_letter"
        ]
        require(
            Counter(channel(r) for r in warnings) == Counter(ALL), "repeated warning during outage"
        )
        require(before["health"]["queue"]["attention_required"] == 2 * len(ALL), "outage counts")
        # The health warning is about the old delivery state. Replaying
        # it on a recovered route used to produce a warning immediately
        # followed by its all-clear, even on an otherwise healthy queue.
        for phase in ("alert", "resolved"):
            seen = {ch: counts[warning_id] for ch, counts in occurrences(p, phase).items()}
            require(
                seen == {ch: int(ch == "control") for ch in p.channels},
                f"delivery warning {phase} after restoration: {seen}",
            )
        p.browser("settled", detail=True)


def smtp_accepted(p):
    """A held QUIT reply after DATA acceptance must not hold the queue open."""
    p.destinations()
    first, fresh = "mail-accepted", "mail-next"
    p.lab.mode["email"] = ["hold-quit"]
    p.report(first)
    wait(p.lab.quit_seen.is_set, 12, "QUIT after acknowledged DATA")
    observed(p, first)
    p.report(fresh)
    observed(p, fresh, channels=[c for c in p.channels if c != "email"], timeout=8)
    try:
        wait(lambda: confirmed(p, first) and confirmed(p, fresh), 4, "mail before QUIT reply")
        prompt = True
    except AssertionError:
        # Continue to distinguish slow settlement from a duplicate after restart.
        prompt = False
    p.snapshot("after-250")
    p.stop(hard=True)
    p.lab.release.set()
    p.start()
    for name in (first, fresh):
        p.report(name)
        observed(p, name)
    wait(lambda: confirmed(p, first) and confirmed(p, fresh), 35, "mail audit after restart")
    for name in (first, fresh):
        p.report(name, 12)
        observed(p, name, 2)
    quiet(p)
    p.browser("acknowledged")
    for name in (first, fresh):
        require(confirmed(p, name, "resolved"), f"missing recovery for {name}")
        exact(p, name, 2)
    require(prompt, "a confirmed SMTP acceptance waited for session cleanup")


def smtp_queue(p):
    """A temporary refusal of one email must let the next message through."""
    p.destinations()
    delayed, fresh = "mail-deferred", "mail-fresh"
    problems = []
    for phase, cpu, count in (("alert", 96, 1), ("resolved", 12, 2)):
        before = len(p.lab.records)
        p.lab.mode["email"] = lambda text: 451 if delayed in text else "ok"
        p.report(delayed, cpu)
        wait(
            lambda before=before: any(
                r["channel"] == "email" and r["behavior"] == 451 for r in p.lab.records[before:]
            ),
            15,
            "mail refusal",
        )
        p.report(fresh, cpu)
        try:
            observed(p, fresh, count, channels=["control"], timeout=6)
            observed(p, fresh, count, timeout=30)
        finally:
            p.lab.mode.clear()
        seen = [r for r in p.lab.records[before:] if r["channel"] == "email"]
        first_fresh = next(i for i, r in enumerate(seen) if fresh in r["text"])
        p.note(
            "fresh-mail",
            phase=phase,
            previousAttempts=first_fresh,
            wait=round(seen[first_fresh]["at"] - seen[0]["at"], 3),
        )
        state = p.snapshot(phase + "-deferred")
        refused = [
            e
            for e in state["entries"]
            if channel(e) == "email"
            and e["outcome"] == "retry"
            and e["type"].endswith("_resolved") == (phase == "resolved")
            and any(delayed in item for item in e["alertIds"])
        ]
        if first_fresh != 1 or len(refused) != 1:
            problems.append((phase, first_fresh, len(refused)))
        observed(p, delayed, count, timeout=30)
        quiet(p)
        exact(p, delayed, count)
        exact(p, fresh, count)
        require(confirmed(p, delayed, phase) and confirmed(p, fresh, phase), f"mail {phase}")
    p.browser("mail-retried")
    require(not problems, f"SMTP attempts ahead of fresh mail vs visible queue retries: {problems}")


def warning(p):
    """One outage, including the notice's own failed copy, needs one warning."""
    p.destinations()
    system = "pulse-system-notification-delivery"
    # A transient failure earns a warning on the fourth attempt. The
    # destination then refuses that warning, changing the queue verdict.
    p.lab.mode["generic"] = lambda text: 400 if system in text else 502
    p.report("warn-target")
    healthy = [c for c in p.channels if c != "generic"]
    observed(p, "warn-target", channels=healthy, timeout=10)
    wait(lambda: p.lab.count("generic", system, False), 175, "first delivery warning")
    observed(p, system, channels=["control"])
    time.sleep(7)
    p.snapshot("budget-change")
    p.browser("warning")
    stats = p.snapshot("still-retrying")["stats"]
    require(stats.get("retrying") == 1 and not stats.get("dlq"), str(stats))
    rejected = [e for e in p.audit() if system in e["alertIds"] and channel(e) == "generic"]
    require(
        len(rejected) == 1 and rejected[0]["outcome"] == "dead_letter",
        f"repeated warning: {rejected}",
    )
    exact(p, system, 1, ["control"])
    exact(p, "warn-target", 1, healthy)
    exact(p, "warn-target", 0, ["generic"])
    # The missed firing must not be replayed after it has cleared.
    p.report("warn-target", 12)
    observed(p, "warn-target", 2, channels=healthy)
    p.lab.mode.clear()
    wait(lambda: not p.api("/notifications/health")["queue"]["attention_required"], 12)
    p.report("warn-fresh")
    observed(p, "warn-fresh")
    quiet(p)
    exact(p, "warn-target", 0, ["generic"])
    exact(p, "warn-fresh")
    p.browser("warning-cleared")


def check_warning_cycles(p, cycles):
    """A repair or dismissal must close the warning at every receiver."""
    system = "pulse-system-notification-delivery"
    for phase in ("alert", "resolved"):
        for ch, counts in occurrences(p, phase).items():
            require(
                counts[system] == cycles,
                f"{ch} expected {cycles} delivery warning {phase} messages, got {counts[system]}",
            )

    # Both warnings reuse the same ID. Match each all-clear to its own
    # occurrence at the destination tested between the warning and Retry.
    events = []
    for row in p.lab.records:
        if row["channel"] != "generic" or not row["accepted"] or row.get("test"):
            continue
        body = json.loads(row["text"])
        for alert in body.get("alerts", []):
            if alert.get("id") == system:
                require(alert.get("startTime"), "saved webhook warning missing its start time")
                events.append((body.get("event"), alert["startTime"]))
    starts = [start for event, start in events if event == "alert"]
    expected = [(event, start) for start in starts for event in ("alert", "resolved")]
    require(
        len(starts) == len(set(starts)) == cycles and events == expected,
        f"saved webhook warnings and recoveries must match by start time: {events}",
    )


def operator_actions(p):
    """Exercise the real retention controls against only the fake receivers."""
    p.destinations()
    p.configure(grouping=4)
    p.browser("empty", detail=True)
    failures = {"generic": 401, "apprise": 403, "email": 552, "ntfy": 400}
    members = ["repair-alpha", "repair-beta"]
    for c, status in failures.items():
        p.lab.mode[c] = lambda text, code=status: code if any(m in text for m in members) else "ok"
    for c in ("slack", "telegram"):
        p.lab.mode[c] = [429 if c == "telegram" else 503]
    for member in members:
        p.report(member)
    good = [c for c in p.channels if c not in failures]
    for member in members:
        observed(p, member, channels=good, timeout=45)
    quiet(p)
    state = p.snapshot("original")
    for member in members:
        exact(p, member, 0, failures)
        exact(p, member, 1, good)
    require(state["health"]["queue"]["dlq"] == 6, "permanent refusal count")
    p.browser("causes", detail=True)
    p.lab.mode.clear()
    before = p.audit()
    p.browser("try-saved")
    tests = [r for r in p.lab.records if r.get("test")]
    require(
        len(tests) == 1 and tests[0]["channel"] == "generic" and tests[0]["accepted"], "test send"
    )
    require(before == p.audit(), "testing a destination changed the delivery log")
    p.browser("retry-action")
    for member in members:
        observed(p, member, timeout=20)
    quiet(p)
    recovered = p.snapshot("after-repair")
    require(not recovered["health"]["queue"]["attention_required"], "retry left a warning")
    check_warning_cycles(p, 1)
    p.browser("repaired", detail=True)
    for member in members:
        exact(p, member, 1)

    p.lab.mode["generic"] = lambda text: 400 if "dismissed-target" in text else "ok"
    p.report("dismissed-target")
    observed(p, "dismissed-target", channels=[c for c in p.channels if c != "generic"])
    quiet(p)
    require(p.snapshot("before-dismiss")["health"]["queue"]["dlq"] == 1, "dismissal fixture")
    p.browser("dismiss-action")
    wait(lambda: not p.api("/notifications/health")["queue"]["attention_required"], 15, "dismissal")
    p.lab.mode.clear()
    p.report("new-after-dismiss")
    observed(p, "new-after-dismiss")
    quiet(p)
    check_warning_cycles(p, 2)
    p.browser("dismissed")
    exact(p, "new-after-dismiss")
    exact(p, "dismissed-target", 0, ["generic"])
    exact(p, "dismissed-target", 1, [c for c in p.channels if c != "generic"])
    require(p.lab.count("generic", "dismissed-target", False) == 1, "dismissal triggered a resend")


def check_holds(p, planned, live):
    # Quiet hours alone also result in no sends. Require the actual flap
    # threshold to be reached before the last firing clears.
    state = p.snapshot("flapping")
    p.browser("quiet")
    reasons = {r["resourceId"]: r for r in state["diagnoses"] if r.get("resourceId")}
    flap = reasons.get("agent:cycling-node", {})
    require(flap.get("flappingActive") and flap["reason"] == "flapping", f"flap not active: {flap}")
    held = reasons.get("agent:" + live, {})
    require(
        held.get("reason", "").startswith("quiet_hours") and held.get("quietHoursReplayAt"),
        f"not held: {held}",
    )
    # Maintenance can suppress creation of the active alert itself.
    under_maintenance = reasons.get("agent:" + planned)
    if under_maintenance:
        require(under_maintenance["reason"] == "operator_maintenance", str(under_maintenance))


def start_flapping(p):
    # A returning reading within two points of the old value is filtered
    # before it can enter the flapping history. Exercise three real firings.
    for percent in (86, 92, 98):
        p.report("cycling-node", percent)
        wait(
            lambda: any(a["resourceId"] == "agent:cycling-node" for a in p.api("/alerts/active")),
            5,
            "returning firing",
        )
        if percent != 98:
            clear_flapping(p)


def clear_flapping(p):
    p.report("cycling-node", 12)
    wait(
        lambda: all(a["resourceId"] != "agent:cycling-node" for a in p.api("/alerts/active")),
        5,
        "returning alert cleared",
    )


def flap_restart(p):
    """A pause in force before the restart must protect the same firing."""
    p.destinations()
    p.configure(
        grouping=4,
        quiet=True,
        flappingEnabled=True,
        flappingThreshold=3,
        flappingWindowSeconds=300,
        flappingCooldownMinutes=1,
    )
    start_flapping(p)
    before = p.snapshot("paused")
    paused = [r for r in before["diagnoses"] if r["reason"] == "flapping"]
    require(len(paused) == 1, "cycling machine did not enter a flapping pause")
    until = dt.datetime.fromisoformat(paused[0]["suppressedUntil"])
    p.configure(quiet=False)
    p.report("live-beside-pause")
    observed(p, "live-beside-pause", timeout=12)
    exact(p, "cycling-node", 0)
    p.stop()
    p.start()
    p.report("cycling-node", 98)
    p.report("live-beside-pause", 12)
    observed(p, "live-beside-pause", 2)
    restored = p.snapshot("after-restart")
    active = [r for r in restored["diagnoses"] if r["resourceId"] == "agent:cycling-node"]
    require(
        len(active) == 1
        and active[0]["reason"] == "flapping"
        and dt.datetime.fromisoformat(active[0]["suppressedUntil"]) == until,
        f"restart changed the flapping deadline: {active}",
    )
    p.browser("pause-after-restart")
    while now() < until:
        p.report("cycling-node", 98)
        time.sleep(min(5, max(0, (until - now()).total_seconds())))
    p.report("cycling-node", 98)
    observed(p, "cycling-node", timeout=15)
    clear_flapping(p)
    observed(p, "cycling-node", 2)
    quiet(p)
    p.browser("after-pause")
    exact(p, "live-beside-pause", 2)
    exact(p, "cycling-node", 2)
    require(confirmed(p, "cycling-node"), "missing firing at the end of the pause")
    require(confirmed(p, "cycling-node", "resolved"), "missing recovery after the pause")
    early = [
        r["channel"]
        for r in p.lab.records
        if "cycling-node" in r["text"] and r["wall"] < until.timestamp()
    ]
    require(not early, f"sent before the original flapping pause ended: {early}")


def check_maintenance_recovery(p, settle, deadline):
    for channel_id in p.channels:
        times = [
            row["wall"]
            for row in p.lab.records
            if row["accepted"] and row["channel"] == channel_id and "second-live" in row["text"]
        ]
        require(
            len(times) == 2 and times[0] < settle.timestamp() <= times[1] < deadline.timestamp(),
            f"{channel_id} expected one recovery between {settle} and {deadline}, got {times}",
        )


def policy(p, timed=False):
    p.destinations()
    p.configure(
        grouping=4,
        flappingEnabled=True,
        flappingThreshold=3,
        flappingWindowSeconds=300,
        flappingCooldownMinutes=1,
    )
    for t in ("planned", "first-live", "second-live"):
        p.report(t, 10)
    p.report("first-live")
    p.report("second-live")
    observed(p, "first-live")
    observed(p, "second-live")
    exact(p, "", 1)
    # First check schedule changes, then in a separate case let the clock
    # release quiet hours while maintenance still holds a real recovery.
    end = (now() + dt.timedelta(minutes=2, seconds=25)).replace(second=0, microsecond=0)
    # The configured end minute is inclusive. Give quiet hours and
    # maintenance different release times.
    maintenance_end = end + dt.timedelta(seconds=45)
    p.maintenance("planned", True, maintenance_end if timed else None)
    p.configure(quiet=True, quiet_end=end - dt.timedelta(minutes=1) if timed else None)
    if timed:
        p.maintenance("second-live", True, maintenance_end)
    p.report("planned")
    p.report("first-live", 10)
    p.report("second-live", 10)
    p.report("held-ongoing")
    p.report("held-clears")
    start_flapping(p)
    check_holds(p, "planned", "held-ongoing")
    clear_flapping(p)
    p.report("held-clears", 10)
    time.sleep(6)
    p.snapshot("quiet")
    exact(p, "", 1)
    p.stop()
    p.start()
    p.report("planned")
    p.report("held-ongoing")
    p.report("held-clears", 10)
    p.report("first-live", 10)
    p.report("second-live", 10)
    time.sleep(5)
    p.snapshot("still-quiet")
    p.browser("still-quiet")
    exact(p, "", 1)
    if timed:
        while now() < end:
            exact(p, "", 1)
            p.report("held-ongoing")
            p.report("second-live", 10)
            p.report("planned")
            time.sleep(min(8, max(0, (end - now()).total_seconds())))
    else:
        p.configure(quiet=False)
    p.report("held-ongoing")
    observed(p, "held-ongoing", timeout=50)
    observed(p, "first-live", 2, timeout=45)
    if timed:
        require(now() < maintenance_end, "delivery delayed through the next window")
        p.snapshot("between-windows")
        while now() < maintenance_end:
            exact(p, "second-live", 1)
            exact(p, "planned", 0)
            p.report("planned", 10)
            p.report("second-live", 10)
            time.sleep(min(5, max(0, (maintenance_end - now()).total_seconds())))
    else:
        observed(p, "second-live", 2, timeout=45)
    p.report("held-ongoing", 10)
    observed(p, "held-ongoing", 2)
    p.report("planned", 10)
    if not timed:
        p.maintenance("planned", False)
    p.report("outside-window")
    observed(p, "outside-window")
    if timed:
        # A maintenance window can close an alert without a healthy reading.
        # Pulse gives it five minutes to come back, beginning at the first
        # post-window check. Allow several delivery ticks for both deadlines.
        settle = maintenance_end + dt.timedelta(minutes=5)
        deadline = settle + dt.timedelta(seconds=30)
        while now() < deadline:
            if now() < settle:
                exact(p, "second-live", 1)
            elif all(p.lab.count(c, "second-live") >= 2 for c in p.channels):
                break
            p.report("second-live", 10)
            p.report("outside-window")
            p.report("planned", 10)
            p.report("held-ongoing", 10)
            p.report("first-live", 10)
            time.sleep(10)
        observed(p, "second-live", 2, timeout=2)
        check_maintenance_recovery(p, settle, deadline)
    quiet(p)
    p.browser("released")
    for t in ("first-live", "second-live", "held-ongoing"):
        exact(p, t, 2)
    for t in ("planned", "held-clears", "cycling-node"):
        exact(p, t, 0)
    exact(p, "outside-window")


def apprise_interruption(p):
    """One Apprise fault must leave room for another incident and its recovery."""
    cli = p.name == "apprise-cli"
    first, other = "affected-alert", "unrelated-alert"
    # Keep the command fault live while inspecting the log, but only for
    # this incident. Other sends must get through before it is repaired.
    fault = "timeout" if cli else 424
    p.lab.mode["apprise"] = lambda text: fault if first in text else "ok"
    p.destinations()
    p.report(first)
    wait(lambda: p.lab.count("apprise", first, False), 12, "Apprise attempt")
    peers = [c for c in p.channels if c != "apprise"]
    observed(p, first, channels=peers, timeout=12)
    p.report(other)
    observed(p, other, channels=peers, timeout=12)

    def failures():
        return [
            e
            for e in p.audit()
            if channel(e) == "apprise"
            and not e["success"]
            and any(first in k for k in e["alertIds"])
        ]

    wait(failures, 30, "Apprise failure in activity")
    observed(p, other, timeout=16)
    p.snapshot("apprise-failure")
    p.browser("apprise-failure", detail=True)
    row = failures()[0]
    require(row["outcome"] == "retry", str(row))
    require(row["failureClass"] == ("connectivity" if cli else "server_error"), str(row))
    require("fixture-private" not in str(row) and "json://" not in str(row), "target leaked")
    if cli:
        require("timed out" in row["errorMessage"].lower(), str(row))
    require(not p.lab.count("apprise", first), "faulty attempt recorded as received")
    # A slow browser pass can span several retries. Include a command that
    # was running at repair and measure from the failure recorded by Pulse.
    with p.lab.lock:
        interrupted = p.lab.count("apprise", first, False)
        p.lab.mode["apprise"] = "ok"
    wait(lambda: len(failures()) >= interrupted, 20, "last interrupted Apprise send")
    last = max(failures(), key=lambda e: e["attempts"])
    require(last["attempts"] == interrupted, "Apprise attempt count differs from receiver")
    delays = (2, 4, 30, 120, 300)
    require(1 <= interrupted <= len(delays), "Apprise exhausted its retries during inspection")
    delay = max(delays[interrupted - 1], 0 if cli else 60)
    due = dt.datetime.fromisoformat(last["timestamp"]).timestamp() + delay
    p.note("apprise-repaired", attempts=interrupted, retryDelay=delay)
    observed(p, first, timeout=max(0, due - time.time()) + 22)
    attempts = [r for r in p.lab.records if r["channel"] == "apprise" and first in r["text"]]
    require(len(attempts) >= 2 and attempts[-1]["accepted"], "missing successful retry")
    require(attempts[-1]["wall"] >= due, "Apprise retried before the delay elapsed")
    require(all(r["behavior"] == fault for r in attempts[:-1]), "unexpected Apprise attempt")
    require(len(failures()) == len(attempts) - 1, "failed attempt missing from the log")
    if not cli:
        require(attempts[1]["at"] - attempts[0]["at"] >= 60, "early retry for HTTP 424")
        fresh = next(
            r
            for r in p.lab.records
            if r["channel"] == "apprise" and other in r["text"] and r["accepted"]
        )
        require(fresh["acceptedAt"] < attempts[1]["at"], "Apprise 424 blocked a new alert")
    for name in (first, other):
        p.report(name, 12)
        observed(p, name, 2)
    quiet(p)
    history = p.audit()
    for name in (first, other):
        exact(p, name, 2)
        for c in p.channels:
            successes = [
                e
                for e in history
                if channel(e) == c and e["success"] and any(name in k for k in e["alertIds"])
            ]
            require(
                len(successes) == 2
                and sum(e["type"].endswith("_resolved") for e in successes) == 1,
                f"{name} firing or recovery missing at {c}",
            )
    if cli:
        require(
            all(
                json.loads(r["text"])["transport"] == "cli"
                for r in p.lab.records
                if r["channel"] == "apprise"
            ),
            "Apprise command was bypassed",
        )
    p.browser("apprise-repaired", detail=True)


scenarios = {
    "apprise-cli": apprise_interruption,
    "apprise-424": apprise_interruption,
    "recovery-in-flight": recovery_in_flight,
    "actions": operator_actions,
    "warning": warning,
    "smtp-queue": smtp_queue,
    "smtp-accepted": smtp_accepted,
    "retry-window": retry_window,
    "outage": lambda p: outage(p, 7205),
    "offline": lambda p: outage(p, 16),
    "group": grouped,
    "storm": lambda p: grouped(p, 80),
    "storm-mixed": mixed_storm,
    "long": lambda p: grouped(p, 48, long_names=True),
    "group-restart": lambda p: grouped(p, restart="kill"),
    "group-graceful": lambda p: grouped(p, restart="graceful"),
    "poison": poison,
    "poison-recovery": lambda p: poison(p, True),
    "kill": lambda p: restart(p, True),
    "graceful": lambda p: restart(p, False),
    "kill-accepted": lambda p: restart(p, True, True),
    "slow-peer": slow_peer,
    "echo": echoed,
    "close-before-accept": lambda p: uncertain(p, "close"),
    "lost-ack": uncertain,
    "truncated": lambda p: uncertain(p, "incomplete"),
    "policy": policy,
    "policy-expiry": lambda p: policy(p, True),
    "flap-restart": flap_restart,
}
