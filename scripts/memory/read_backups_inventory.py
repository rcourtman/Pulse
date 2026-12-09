#!/usr/bin/env python3
"""Count rows served by the disposable memory-watch Pulse Backups APIs."""

import json
import subprocess
import sys

SURFACES = {
    "pve": ("storageBackups", "totalStorageBackups"),
    "pbs": ("backups", "totalBackups"),
}


def observe(port: int, source: str) -> dict:
    rows_key, total_key = SURFACES[source]
    try:
        read = subprocess.run(
            ["curl", "--disable", "--noproxy", "*", "--silent", "--max-time", "5",
             "--max-filesize", str(16 * 1024 * 1024), "--write-out", "\n%{http_code}",
             f"http://127.0.0.1:{port}/api/backups/{source}"],
            stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, timeout=6, check=False,
        )
    except (OSError, subprocess.TimeoutExpired):
        return {"status": "transport-unavailable"}
    if read.returncode:
        return {"status": "transport-unavailable", "curl_exit": read.returncode}
    body, _, code = read.stdout.rpartition(b"\n")
    if code != b"200":
        return {"status": "http-unavailable", "http_status": int(code) if code.isdigit() else None}
    try:
        payload = json.loads(body)
        rows = payload["data"][rows_key]
        total = payload["meta"][total_key]
    except (ValueError, TypeError, KeyError):
        return {"status": "invalid-inventory"}
    if (not isinstance(rows, list) or any(not isinstance(row, dict) for row in rows)
            or type(total) is not int or total != len(rows)):
        return {"status": "invalid-inventory"}
    observation = {"status": "observed", "rows": total}
    if source == "pbs":
        by_datastore: dict[str, dict[str, int]] = {}
        for row in rows:
            instance, datastore = row.get("instance"), row.get("datastore")
            if not all(isinstance(key, str) and key.strip() for key in (instance, datastore)):
                # The total is known even when the response cannot attribute it.
                break
            stores = by_datastore.setdefault(instance, {})
            stores[datastore] = stores.get(datastore, 0) + 1
        else:
            observation["rows_by_datastore"] = by_datastore
    return observation


if __name__ == "__main__":
    port = int(sys.argv[1])
    if not 1 <= port <= 65535:
        sys.exit("Invalid disposable Pulse port")
    print(json.dumps({source: observe(port, source) for source in SURFACES}, sort_keys=True))
