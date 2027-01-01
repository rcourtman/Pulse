# Check alert delivery against local receivers

This suite starts the real server with an empty store. It submits agent CPU
reports through the API, accepts or refuses the resulting notifications on
loopback, and opens Alerts in Chromium. It never needs an account with a
notification provider.

## Run a check

Use a Linux test host with Python 3.11 or later, OpenSSL, Bubblewrap, Node and
the repository's Playwright Chromium installation. The host must allow
unprivileged user and network namespaces. Install the integration dependencies
under `tests/integration` and build Pulse with its production frontend first.

From the repository root, give the runner an executable and a new output
directory. The default run covers a healthy firing and recovery, HTTP 400 and
500 with their SMTP equivalents, a group and an interrupted send.

```sh
bash tests/integration/notification-delivery/run.sh ./pulse ./delivery-check
```

Append individual cases to select them. Each run and each case has its own
directory, so a rerun cannot reuse a store or overwrite an earlier observation.

```sh
bash tests/integration/notification-delivery/run.sh ./pulse ./delivery-groups group-restart poison poison-recovery
bash tests/integration/notification-delivery/run.sh ./pulse ./delivery-policy policy policy-expiry
bash tests/integration/notification-delivery/run.sh ./pulse ./delivery-all all
```

Allow over two hours for the full run. The outage uses wall time. Run the
offline tests for the fixtures from `tests/integration/notification-delivery`
with `python3 -B -m unittest discover -s __tests__` and
`node --test __tests__/browser.test.cjs`.

The runner clears the process environment, mounts only the executable, system
dependencies, test files, browser and evidence directory, and starts a private
network namespace with loopback only. It checks the interfaces and resolver
before starting Pulse. The DNS case removes the test name from the private
hosts file while the only configured resolver is unavailable on loopback.
It checks a failed lookup and restores the name without changing the destination.
If isolation is unavailable the run stops. Do not run the driver against a
live installation.

## What each case exercises

The nine receivers are SMTP, ntfy, Gotify, Pushover, Telegram, Discord, Slack,
a generic webhook and HTTP Apprise. A separate generic webhook remains healthy
to show whether another destination delayed it. Each receiver records the
request and its acceptance separately. A request that was refused or timed out
does not count as a delivery.

In `awkward` and `group`, Chromium also opens the HTML from the local mail
receiver. Check the alert and its recovery at five widths, down to 320
pixels. One long resource must leave the other readings and labels
intact. Recovery links must work with the original identifiers. The
email cannot run scripts or make network requests.

| Cases | Evidence to check |
| --- | --- |
| `normal`, `awkward`, `echo` | One send per event, valid Unicode and escaping, no duplicate from an echoed message. |
| `400`, `401`, `403`, `tls` | Permanent failure on the first attempt, named destination and a working peer. |
| `429`, `500`, `502`, `503`, `504`, `retry-window` | The receiver can recover without an early retry or a duplicate send. |
| `dns`, `timeout`, `slow`, `slow-peer` | Failed lookup, missing or late reply and progress at other destinations. |
| `smtp-queue` | A live email follows a temporary SMTP refusal without waiting for multiple transport attempts. Repeat for recovery. |
| `smtp-accepted` | The mail server accepts DATA and withholds its reply to QUIT. Check another alert and restart before releasing the session. |
| `apprise-cli` | A private Apprise command reads the title and standard input. One alert times out until repair. Check the cause, retries, new incident and recoveries. |
| `apprise-424` | The Apprise API reports a failed dependency. Only the affected message waits for the minute retry delay. |
| `group`, `group-restart`, `long`, `storm` | Every firing and recovery appears once in successful batch membership. Check actual message counts and size limits separately. |
| `group-graceful` | Shut down while four warnings wait for their group, then recheck the same warnings and their recoveries after restart. |
| `storm-mixed` | A slow ntfy request, a refused webhook member and a fresh firing overlap. Inspect the one refused member before and after retry. |
| `poison`, `poison-recovery` | An explicitly rejected member cannot strand the rest of a group. Manual retry sends only the refused member. |
| `policy`, `policy-expiry` | Quiet hours, maintenance, flapping and recovery through a restart, with a changed schedule or elapsed windows. |
| `flap-restart` | A flapping alert persists through a restart. Check the original pause deadline, a healthy peer and recovery after the hold. |
| `recovery-in-flight`, `graceful`, `kill` | A quick recovery, shutdown and abrupt restart while requests are in flight. |
| `offline`, `outage`, `warning` | Connection loss, exhausted retries and the standing delivery warning. A fresh success releases the still-open alert. Only the working control should get the old outage warning and its recovery. |
| `actions` | Load and filter the log, inspect a group and test a saved webhook. Check the warning and all-clear at each destination after Retry and again after Dismiss. |
| `close-before-accept`, `lost-ack` | Identical disconnects before and after acceptance. Only the receiver knows which one happened. |
| `kill-accepted`, `truncated` | A receiver accepts before Pulse stops or an incomplete HTTP response arrives. Inspect actual copies separately from the audit. |

## Read the results

`result.json` records the case outcomes. The run also records the checkout
and executable hash. For each case, compare these files.

- `wire.json` counts requests and acceptances at the receivers, including
  the healthy control. Filter on the alert in question. Another alert or a
  delivery warning can legitimately arrive at the same destination.
- `timeline.json` gives the report, restart, maintenance and browser times.
  `end.json` and the intermediate snapshots contain queue counts, diagnoses
  and delivery attempts. Several attempts can refer to one message.
- The browser captures include screenshots, visible text, geometry and any
  interaction errors for Alerts, Notifications and Alerts, Overview. Inspect
  the pixels in addition to checking the assertions.

The wire observer can see an acceptance that Pulse could not record. A
receiver that acts before returning a complete acknowledgement can see a
second copy on retry. The `lost-ack`, `truncated` and `kill-accepted` cases
count that copy as a failure, even when the log shows just one success.
The `all` run includes them, finishes the remaining cases and exits with
status 1 if any case failed. Compare `close-before-accept` to see what a
retry protects when the receiver did nothing before disconnecting.

In `truncated`, the HTTP connection ends before the advertised length.
Pushover, Telegram, ntfy, Gotify and Slack have already sent a complete
success reply. Require one request and no failure in Recent delivery
activity for each. Discord, the generic webhook and Apprise have not
returned a recognisable receipt. Count their copies too.

In both disconnect tests and both abrupt restarts, compare `messageId`
for email and `sequenceId` for ntfy. The retry must keep the original
ID, even if the receiver did nothing. A new alert and a recovery need
their own IDs. Mailboxes can recognise a retransmission and ntfy clients
can update the existing notification. Matching IDs alone do not prove
that only one copy arrived.

Check Pushover requests for the same message at least five seconds
apart after server failures, missing replies and abrupt restarts.
An unrelated message can still go out during that interval.

These checks cannot prove inbox receipt, the behavior of a hosted provider,
or exactly-once delivery across two independent systems.
