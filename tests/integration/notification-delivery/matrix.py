"""Run the delivery matrix inside the isolated loopback environment."""

import argparse
import http.client
import subprocess
import time
import traceback

from checks import channel, check_delivery_records, check_pushover_interval, exact, observed, quiet
from pulse import ALL, OUT, Pulse, now, require_loopback, wait, write_json
from receivers import require
from scenarios import scenarios

TYPES = {
    400: "rejected",
    401: "authentication",
    403: "authentication",
    429: "rate_limited",
    500: "server_error",
    502: "server_error",
    503: "server_error",
    504: "server_error",
    "timeout": "connectivity",
    "dns": "connectivity",
    "tls": "tls",
}
SMTP = {400: 550, 401: 535, 403: 553, 429: 452, 500: 450, 502: 451, 503: 421, 504: 450}


def smoke(p, flavor):
    p.destinations()
    machine = "case-" + flavor
    pretty = {
        # The unbroken label must also fit in a narrow HTML email.
        "awkward": machine + ' "a&b" <foo> _x [temp]* \\ Ω 🚨 @everyone <!channel> / ping?bar ' + "x" * 120,
    }.get(flavor)
    p.report(machine, 96, pretty)
    observed(p, machine)
    p.snapshot("firing")
    p.report(machine, 96, pretty)
    p.report(machine, 12, pretty)
    observed(p, machine, 2)
    quiet(p)
    exact(p, machine, 2)
    exact(p, "", 2)
    if pretty:
        for record in p.lab.records:
            require(
                "Ω" in record["text"] and "🚨" in record["text"],
                f"lost Unicode: {record['channel']}",
            )
    entries = p.audit()
    for c in p.channels:
        rows = [e for e in entries if channel(e) == c and e["success"]]
        require(
            len(rows) == 2 and sum(e["type"].endswith("_resolved") for e in rows) == 1,
            f"firing/recovery receipts {c}: {[(channel(e), e['type']) for e in entries]}",
        )
    p.browser(flavor)


def fault(p, mode):
    if mode.isdigit():
        mode = int(mode)
    terminal = mode in (400, 401, 403, "tls")
    for c in ALL:
        action = SMTP.get(mode, mode) if c == "email" else mode
        if mode not in ("dns", "tls"):
            p.lab.mode[c] = action if terminal else [action]
    p.destinations(mode if mode in ("dns", "tls") else "plain")
    machine = f"case-{mode}"
    start = time.monotonic()
    p.report(machine)
    observed(p, machine, channels=["control"], timeout=12)
    require(time.monotonic() - start < 12, "blocked healthy destination")
    if mode == "slow":
        observed(p, machine)
        quiet(p)
        exact(p, machine)
        require(
            all(p.lab.count(c, machine, False) == 1 for c in p.channels), "slow destination retried"
        )
        p.browser("slow")
        return

    def failures():
        return {
            channel(e): e
            for e in p.audit()
            if not e["success"] and any(machine in i for i in e["alertIds"])
        }

    wait(
        lambda: len(failures()) >= len(ALL),
        timeout=55 if mode == "timeout" else 45,
        description="all failed destinations",
    )
    p.snapshot("failed")
    one = failures()
    for c in ALL:
        expected = TYPES[mode]
        if c == "email":
            expected = {403: "rejected", 429: "server_error"}.get(mode, expected)
        require(c in one, f"missing audit {c}: {list(one)}")
        row = one[c]
        require(row.get("failureClass") == expected, f"{c} {mode} got {row}, want {expected}")
        require(row["outcome"] == ("dead_letter" if terminal else "retry"), str(row))
        require("fixture-" not in str(row), "provider content or credential leaked")
    if not terminal:
        p.browser("failure", detail=mode == "dns")
    if mode == "dns":
        require(
            not any(r["channel"] in ALL for r in p.lab.records),
            "a receiver saw traffic while its name did not resolve",
        )
        p.set_receiver_resolution(True)
    if not terminal:
        observed(p, machine, timeout=85)
        if mode != "dns":
            check_pushover_interval(p.lab.records, machine)
        if mode == "timeout":
            require(p.lab.count("email", "no greeting", False) == 1, "hidden SMTP attempts")
        for c in ALL:
            attempts = [r for r in p.lab.records if r["channel"] == c and machine in r["text"]]
            if mode in (429, 503) and c != "email":
                require(attempts[1]["at"] - attempts[0]["at"] >= 7.8, f"early retry {c}")
    else:
        exact(p, machine, 0, ALL)
        require(
            p.api("/notifications/health")["queue"]["attention_required"] >= len(ALL),
            "no terminal warning",
        )
    p.lab.mode.clear()
    sibling = f"other-{mode}"
    p.report(sibling)
    observed(p, sibling, channels=["control"], timeout=12)
    if mode != "tls":
        observed(p, sibling)
    quiet(p)
    exact(p, machine, 1, ["control"])
    exact(p, machine, 0 if terminal else 1, ALL)
    exact(p, sibling, 1, ["control"])
    exact(p, sibling, 0 if mode == "tls" else 1, ALL)
    if terminal:
        for c in ALL:
            require(one[c]["attempts"] == 1, "permanent failure retried")
        exact(p, "pulse-system-notification-delivery", 1, ["control"])
    p.browser("result", detail=mode in (400, 401, "tls"))
    if terminal:
        system = [e for e in p.audit() if "pulse-system-notification-delivery" in e["alertIds"]]
        require(
            system and all(e.get("destinationId") for e in system),
            f"missing system alert destinations: {[(e['type'], e.get('destinationId')) for e in system]}",
        )
        require(all(channel(e) in p.channels for e in system), "unknown system alert destination")
        for row in system:
            if channel(row) in ALL:
                require(
                    row["destinationId"] == one[channel(row)]["destinationId"],
                    "different system alert destination",
                )


def run(case):
    print(now().isoformat(), "START", case, flush=True)
    started = time.monotonic()
    out = {"case": case}
    try:
        with Pulse(case) as p:
            if case in ("normal", "awkward"):
                smoke(p, case)
            elif case in [str(k) for k in TYPES] + ["slow"]:
                fault(p, case)
            else:
                scenarios[case](p)
            check_delivery_records(p.audit(), p.lab.records)
        out.update(result="PASS")
    except (
        AssertionError,
        OSError,
        RuntimeError,
        ValueError,
        http.client.HTTPException,
        subprocess.SubprocessError,
    ) as e:
        out.update(result="FAIL", error=str(e)[:800])
        traceback.print_exc(limit=5)
    out["seconds"] = round(time.monotonic() - started, 2)
    write_json(OUT / (case + ".json"), out)
    print(now().isoformat(), out, flush=True)
    return out


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("cases", nargs="*", help="One or more cases, or all for the full matrix")
    args = parser.parse_args()
    normal = ["normal", "awkward", *map(str, TYPES), "slow"]
    available = [*normal, *scenarios]
    cases = (
        available
        if args.cases == ["all"]
        else args.cases or ["normal", "400", "500", "group", "kill"]
    )
    if any(c not in available for c in cases) or len(cases) != len(set(cases)):
        parser.error("Choose unique cases from " + ", ".join(available))
    require_loopback()
    results = []
    for case in cases:
        results.append(run(case))
        write_json(OUT / "result.json", results)
    return int(any(r["result"] != "PASS" for r in results))


if __name__ == "__main__":
    raise SystemExit(main())
