# Push checks

A push check watches a job that Pulse cannot probe: a nightly backup, a cron
job, or a script behind a firewall. The job calls a private Pulse URL when it
finishes. If no call arrives in time, or the job reports a failure, Pulse
raises an availability alert.

## Create a push check

1. Open **Availability** and select **Add check**.
2. Choose the **Scheduled job / backup (Push)** preset.
3. Give the check a **Name**, such as `Nightly backup`.
4. Choose a **Schedule type**:
   - **Every interval** expects a ping at least once in each interval.
   - **Cron schedule (UTC)** takes a five-field expression in UTC. For example,
     `0 3 * * *` expects a ping after 03:00 UTC each day.
5. Set the **Grace period (seconds)** long enough for the job to finish.
6. Save the check, then copy its **Ping URL** or `curl` command into your job.

The check says **Waiting for ping** until the job first calls the URL. It
cannot alert before then, so run the job once to confirm that the call arrives.
Once a check has reported, Pulse remembers its schedule across restarts and
waits five minutes after startup before calling any deadline missed. Pausing a
check ignores pings while paused and counts the next deadline from when it is
resumed.

One missed ping or reported failure raises an alert. To allow more, raise the
check's **Failure threshold**. Each further missed ping counts as another
failure.

## Call Pulse from your job

The URL accepts `GET`, `POST` and `HEAD`. It needs no sign-in or API token.

| Call | Effect |
|------|--------|
| `/api/push/{token}` | The job succeeded. |
| `/api/push/{token}/start` | The job started. Pulse uses this to work out the run time. |
| `/api/push/{token}/fail` | The job failed. |

You can add these parameters:

- `msg`: a short note, such as `?msg=disk+full`. A `POST` can send it as plain
  text in the body instead, up to 1 KiB.
- `ping`: the run time in milliseconds, if your job measures its own.
- `status`: `up` or `down`, for tools that can call only one URL.

This wrapper reports the start and the result, and keeps the job's exit code:

```bash
#!/usr/bin/env bash
PING_URL="https://pulse.example.com/api/push/YOUR_TOKEN"

curl -fsS -m 10 --retry 3 "$PING_URL/start" >/dev/null

/usr/local/bin/run-backup.sh
result=$?

if [ "$result" -eq 0 ]; then
  curl -fsS -m 10 --retry 3 "$PING_URL" >/dev/null
else
  curl -fsS -m 10 --retry 3 "$PING_URL/fail?msg=exit+$result" >/dev/null
fi
exit "$result"
```

## Keep the URL private

Anyone with the Ping URL can report for that job. If it leaks, edit the check,
select **Rotate URL**, then **Confirm rotate URL**, and copy the new URL into
your job. The old one stops working at once and answers `404`.

Pulse answers `429` to a job that calls too often, and `413` to a body over
1 KiB.
