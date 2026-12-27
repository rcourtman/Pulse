"""Stand in for the Apprise command in a private Pulse process."""

import http.client
import json
import re
import sys


def parse_args(args):
    if len(args) != 3 or args[0] != "-t" or not args[1].strip():
        raise ValueError("expected a title and one test target")
    target = re.fullmatch(r"json://127\.0\.0\.1:([0-9]{1,5})/notify", args[2])
    if not target or not 1024 < int(target[1]) <= 65535:
        raise ValueError("only the local test receiver is allowed")
    return args[1], int(target[1])


def main():
    title, port = parse_args(sys.argv[1:])
    body = sys.stdin.buffer.read().decode("utf-8")
    # Share the observer with HTTP mode. It records each invocation even
    # when it holds the response until Pulse stops this child process.
    payload = json.dumps({"title": title, "body": body, "transport": "cli"})
    conn = http.client.HTTPConnection("127.0.0.1", port, timeout=45)
    try:
        conn.request("POST", "/notify", payload, {"Content-Type": "application/json"})
        return 0 if conn.getresponse().status == 200 else 1
    finally:
        conn.close()


if __name__ == "__main__":
    sys.exit(main())
