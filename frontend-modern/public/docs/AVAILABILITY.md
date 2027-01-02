# Check websites, services and devices

Use availability checks when you need to know whether a website, service port
or device responds, without installing an agent on the target. Local checks
run on the Pulse server and are included in Community. Pro adds checks from
connected agents at other observation locations.

An availability check answers a narrower question than full machine monitoring.
A responding port does not prove the application behind it is working, and a
successful HTTP response does not prove every business operation succeeds.

## Choose the check for your question

| Question | Check | Limit to remember |
| --- | --- | --- |
| Does this device answer ping? | ICMP | A device or firewall can block ping even while a service works. |
| Can this location connect to the service port? | TCP | A connection is not an application transaction. |
| Does this UDP service return the expected response? | UDP, response required | Configure the request and expected response for that service. |
| Is there evidence a UDP port is closed? | UDP, open or filtered | Silence is indeterminate, not proof of reachability. |
| Does this DNS server resolve names as expected? | DNS | Tests the configured resolver over UDP or TCP (default port 53) and checks RCODE and optional expected record answers. |
| Does this web endpoint respond with an acceptable status? | HTTP or HTTPS | Pick a useful health path rather than assuming a landing page proves application health. |
| Is this HTTPS certificate valid and approaching expiry? | HTTPS | Certificate checks are enabled by default, with a 30-day warning unless overridden or disabled. |

See [protocols and target settings](CONFIGURATION.md) for fields and UDP
policies, or [check DNS answers](#check-that-dns-answers-correctly).

## Add a local check

1. For your first check, open **Settings → Monitoring → Availability checks**
   and add one. **Availability** then appears in the main navigation, where you
   can select **Add check** for the next.
2. Choose its **Target type**, give it a name, choose its protocol, and enter
   the address and any required port or path. The Pulse server must be able to
   resolve and reach that address.
3. Review the polling interval, timeout and failure threshold. A missed check
   is evaluated under those settings, not a promise of an immediate alert.
4. Save the enabled target and inspect its observations. Use **This Pulse
   server** as the observation location for a local check.
5. Configure [alert destinations and verify delivery](ALERTING.md#choose-where-notifications-go).
   A saved check alone does not establish that a recipient will be notified.

From a check's detail drawer on **Availability**, administrators can run
**Test now**, **Pause** or **Resume**, and **Edit**, and inspect its status
timeline and response-time history across **24h**, **7d**, **30d** and **1y**.
Pausing or deleting a saved check retires its pending local poll from the
scheduler queue so removed checks do not keep scheduling follow-up polls.
Deleting a check also clears its scheduler health, retry, failure, dead-letter
and staleness entries so removed checks do not leave stale errors behind.
Local probes cancelled during a server reload or shutdown are discarded rather
than recording false unreachable failures or history rows, and in-flight local
or remote results for a check that was paused, deleted, edited or reassigned
to remote-only locations are dropped instead of restoring outdated state.

In the **Availability** table, pressing `Escape` closes the expanded check
detail drawer without interfering with open dialogs or form inputs outside the
detail row. When search or health filters match no checks, the **No checks
match current filters** empty state includes a **Reset filters** button to
restore the full list.

Switching checks or switching organizations clears prior check history
immediately and discards superseded in-flight history requests so readings from
one check cannot bleed into another. If a history fetch fails, both **Table**
and **Fleet** views display an amber warning notice (**History unavailable.
Current health is unchanged.**) with an inline **Retry** button instead of
silently showing dashes, and the check detail drawer displays the history error
in an amber warning notice with **Retry** (reserving red for unreachable check
outages). Inside the detail drawer, both the status timeline and the
response-time chart support keyboard (`Left`/`Right`, `Home`, `End`, `Escape`)
and touch inspection.

Keep credentials and private target addresses out of public screenshots and
support reports. Use a service you own or are authorised to monitor.

The target type says what the check is on, and every page reads it:

| Target type | Use it for | On the map |
| --- | --- | --- |
| Website or service | A site, an API, a port | **Checks** |
| Machine or server | A computer without a Pulse agent | **Checks** |
| Router or firewall, Switch, Access point | Network gear | **Ways in**, as that device |
| Other device | A printer, a UPS, a sensor | **Checks** |

A machine check does not add the computer to **Machines**. That takes a Pulse
agent.

The router, switch and access point types need a Pulse server that knows
them. Before downgrading to an older release, set those checks to **Other
device**: an older server cannot run a check of a type it does not know, and
reports it unreachable.

See [Add your router, switch or access point](MAP.md#add-your-router-switch-or-access-point).

## Show checks in groups

On **Availability**, open **View** and choose **Grouped** to put related checks
under one heading, in both **Table** and **Fleet**. **List** returns to the
plain view, which is the default. The choice is kept in the page address, so a
bookmark for a wall screen opens the same way, and in this browser. The option
appears once at least one check has a group.

Each check appears in one group:

1. The **Group** set in the check's own settings, if there is one.
2. Otherwise, the first tag of the Proxmox VM or container, or vSphere VM or
   host, the check is attached to. Set a **Group** when a workload has several
   tags and you want a different one.
3. Otherwise, **Ungrouped**.

Names that differ only in upper and lower case are one group. Container labels
and agent tags are not used. Groups with an offline check come first, then
groups that need attention, then the rest by name. Each heading shows how many
checks it holds and what is wrong. Inside a group, problems lead until you sort
by a column. Filters apply as usual, headings count only the checks shown, and
search also matches group names while checks are grouped.

## Read uptime over longer ranges

Pulse shows an uptime percentage once it has observed at least 90% of the
selected range. Until then, **Fleet** and the check's detail drawer show
**Insufficient coverage** with the time observed so far, and the **Table** view
shows a dash. A new check needs roughly this long:

| Range | Observed time needed |
| --- | --- |
| **24h** | About 22 hours |
| **7d** | Just over 6 days |
| **30d** | 27 days |
| **1y** | About 11 months |

Switch to a shorter range to see a percentage sooner. Time when the check was
paused or Pulse was not running counts as unobserved, not as an outage, so a
long gap can bring **Insufficient coverage** back.

**Mostly inconclusive results** means that more than 10% of the observed time
had no clear answer, such as a UDP check that got no reply. The percentage
compares reachable time with unreachable time and leaves unclear results out.

Editing a check keeps its history. Deleting it removes the history for good, so
pause a check you may want again.

## Read stale and non-fresh check states

When any enabled check currently matching your search and status filters has stopped receiving fresh observations or has a silent remote probe agent, **Availability** shows a warning banner above both the **Table** and **Fleet** views: **Some availability check readings are stale.** It notes that affected checks show the last result received before polling stopped and that newer outages or recoveries may be missing. The banner names up to three stale checks, longest silence first (ranking checks that have never delivered a reading since startup first), with each check's own last reading age (ignoring linked host-agent heartbeats), and ends with a count such as **and 2 more checks** when additional checks are stale. Where needed, each named check includes its remote probe host (`via <host>`), partial multi-location reporting (`X/Y locations`), or endpoint address when two stale checks share a name. Paused or disabled checks are excluded from the banner.

In both the **Availability** Table and Fleet views, a check that needs attention shows an amber cue alongside its last recorded result instead of hiding the prior measurement or relying only on a hover tooltip. Stale checks (past their validity window, with a silent remote probe agent, or marked stale by backend health `telemetry_stale` even without a poll interval) leave **Healthy**, join **Attention**, show an amber **Stale** status indicator, and use warning tone instead of healthy green while preserving the last measured latency or failure. Table rows and Fleet tiles append a live-ticking silence age (`Stale · <age>` or `No recent probe report · <age>`, derived from the probe's own `lastChecked` or availability `lastSeen` timestamp while ignoring pre-2000 zero timestamps and linked host agents). Opening a stale check's detail drawer in either Table or Fleet view shows an inline warning notice (**Readings are stale.** or **No recent probe report.**) whose live-ticking silence age (and any last error) stays inside `aria-live="off"` so screen readers do not re-announce every tick:

| Cue | What it means |
| --- | --- |
| **No recent probe report** | A remote probe agent assigned to the check has stopped reporting, so Pulse marks the check stale even if no local poll interval is set, with a live-ticking silence age (`No recent probe report · <age>`). |
| **Stale** | The latest observation is older than its validity window or marked stale by backend health. The last measured latency or failure stays visible alongside a live-ticking silence age (`Stale · <age>`), but it is not a current healthy reading. |
| **Freshness unknown** | Pulse has a prior check result without a poll interval or validity window to confirm that it is current. The result uses warning styling instead of healthy green. |
| **Identity unresolved** | The check's **Link to resource** setting names a resource Pulse does not currently discover, so its status cannot appear on that resource's row. Edit the check to pick a current resource or clear the link. The check stays visible as its own availability entry. |
| **Ambiguous match** | The check has no resource link and its IP address or full hostname exactly matches more than one resource, so Pulse keeps the check separate rather than attaching it to the wrong resource. Use **Link to resource** to choose the right one. |

When a check runs from more than one observation location, both Table and Fleet views show `X/Y locations reporting` as the probe source instead of **Local Pulse**, so you can see at a glance how many configured locations are currently reporting.

In **Docker → Applications**, attached **Service checks** apply the same freshness distinction: a check with an expired observation shows an amber **Stale reading** cue, and a prior result without a poll interval or validity window shows **Freshness unknown** with warning styling instead of a healthy green dot. Last measured latency and hover detail stay visible, red and amber probe failures (including unavailable, failed, HTTP 4xx/5xx, indeterminate, degraded, or disagreed multi-location outcomes) stay ahead of staleness, and **Disabled** checks remain muted.

**Checked** and **Last Healthy** times, stale-check warnings and silence ages use the Pulse server's clock. A wrong clock on the computer you are viewing from cannot mark live checks as stale or hide stale ones.

## Check from another network with Pro

In the check editor's **Observation locations**, select a connected Pulse agent
running at the location you care about, such as a cloud VM or another site.
You do not need an agent on the service being checked. Keep **This Pulse
server** selected for a local observation too, or deselect it for agent-only
checks.

The assigned agent receives signed configuration, executes the check and
reports its results to Pulse. Results stay separate by location: a service can
be reachable locally while the outside path fails. Choose the location to
match the path you actually want to test.

If a probe stops reporting, Pulse treats that location as indeterminate rather
than asserting that the target is down. Eligible stale probes can raise a
warning through the normal alert policies. The [external-probe reference](CONFIGURATION.md#external-probes-pro)
documents the missing-report window and how duplicate agent-offline warnings
are avoided.

Pausing a check clears its pre-pause observations and external-probe grace
tracking without raising stale-probe errors while paused. Resuming the check
starts a fresh first-report grace window instead of immediately reporting an
unavailable probe.

## Detect when Pulse cannot alert

Remote agents do not send notifications directly. Pulse must still be running,
receive the observations and reach the notification destination. Moving a
probe outside your site does not provide independent alert delivery if the
Pulse server or the site's outbound connection fails.

For that failure, configure **Alerts → Notifications → External watchdog**
using an independent Healthchecks-compatible service. Follow the
[external-watchdog recipe](TROUBLESHOOTING.md#no-alert-when-pulse-power-or-internet-goes-down)
to place it outside the relevant failure boundary and verify actual recipient
delivery in an authorised test environment. A healthy heartbeat indicates
monitoring-loop progress and that polls are still completing. One stuck
system does not turn it to `/fail` while Pulse keeps polling the others, so it
does not show that every system is being polled, that every alert was
delivered or that every service is available externally.

Seven safeguards prevent stale or skipped work from masking a stall:

- A scheduled poll deferred by an open circuit breaker keeps its retry slot
  without counting as poll progress, so repeated breaker deferrals cannot hide
  a stalled poll loop.
- When due scheduled polls sit unclaimed past the poll stall budget without a
  worker dequeueing or returning work, Pulse withholds a healthy heartbeat and
  sends `/fail`. The dispatch stall timer ages from the continuous due backlog
  rather than the heap head, so backdating or retiming another queued item does
  not hide stalled dispatch, while an empty or future-only queue resets the
  timer and stays healthy.
- Pulse re-reads monitoring progress before every watchdog HTTP attempt,
  including retries after a transient delivery failure, so an expired healthy
  sample cannot renew the external heartbeat and a recovered monitor stops
  sending `/fail`.
- Removing a claimed target forgets its earlier poll returns immediately, and
  its retired worker cannot vouch for a replacement under the same scheduler
  key when it eventually returns.
- When both ordinary poll-cycle slots remain occupied past the poll timeout plus
  grace (including before either cycle claims work or during post-plan
  alert-state projection), Pulse treats the newer cycle's start as when
  ordinary capacity became blocked and sends `/fail`. One slow cycle or a
  detached Availability planning pass does not trigger this rule. If an
  ordinary cycle panics, it keeps its slot and progress markers occupied until
  synchronous panic-recovery logging returns, so excess ticks skip once both
  slots are full and the same dual-cycle stall check still applies. If local
  Availability readings stop while the detached planning phase returns to zero,
  check `pulse_scheduler_availability_roster_reads_total` (`result="error"`,
  `"empty"`, or `"targets"`, process-wide with no workspace or target
  identities): rising `result="error"` over fresh scrapes means Pulse could not
  read the saved Availability catalog during planning (check configuration
  storage), `result="empty"` means the catalog had no enabled local checks
  (including agent-only setups), `result="targets"` means at least one enabled
  local check was found, and a read alone does not prove a task was queued or a
  check ran.
- For agent report intake, a successful sibling report apply keeps heartbeats
  healthy while another apply stays wedged only for the three-minute stall
  window. Once three minutes pass without another completed apply while that
  report remains blocked, Pulse sends `/fail`.
- For persistent metrics storage (`metrics.db`), an active write or an unbroken
  streak of write errors lasting three minutes marks metrics ingestion stalled
  (one-time startup maintenance suppresses stall reporting for at most 35
  minutes) and sends `/fail` to the external watchdog. Independently of external
  watchdog configuration, Pulse also checks lock-free ingestion health every 30
  seconds and raises the recoverable in-app `metrics-persistence` warning alert
  (displayed as **Metrics Persistence**, with a direct **Check metrics storage
  health** link on its active card in **Alerts → Overview**) until writes
  recover cleanly. See
  [Persistence Health and Stall Detection](METRICS_HISTORY.md#persistence-health-and-stall-detection).

The status badge in **External watchdog** separates live heartbeats from a quiet
sender or a stale browser status read:

| Status badge | What it means |
| --- | --- |
| **Heartbeat healthy** | Pulse sent an accepted success ping within the recommended 3-minute grace period. |
| **No recent heartbeat** | The browser read status from Pulse, but **Last success** has reached or passed the recommended grace period. A live status read does not mean a heartbeat was sent. |
| **Status read overdue** | The browser has not received a fresh watchdog status read for two 30-second poll intervals (60 seconds). Displayed figures are the last known snapshot until a new read succeeds. |
| **Status unavailable** | The latest watchdog status request failed or returned an incomplete snapshot (including a `healthy` response without a recorded successful heartbeat). Use **Refresh** to retry. Any figures shown below remain the last known snapshot rather than claiming recovery. |
| **Delivery failing** | Pulse could not deliver a heartbeat to the configured watchdog URL. Check **Consecutive failures** and any recorded error message. |
| **Monitoring stalled** | Pulse detected stalled monitoring work: its main loop, polling, agent report processing or metrics storage. It attempts a `/fail` signal, but this badge does not confirm delivery. |
| **Starting** / **Not configured** / **Configuration invalid** / **Configuration unavailable** | Startup or watchdog configuration states before ordinary heartbeats can run. |

If you see **Monitoring stalled**, check **Consecutive failures** and any error
shown in Pulse. Then check the remote watchdog for the failure signal and its
notification history. **Last success** is the last accepted healthy heartbeat,
not a receipt for the failure signal or a notification. When `/api/health` still
answers while the dashboard or monitoring loop is stuck, preserve the diagnostic
evidence described in [System Health](API.md#system-health) and
[stalled-dashboard troubleshooting](TROUBLESHOOTING.md#health-is-green-but-the-dashboard-is-stalled)
before restarting Pulse.

In **Alerts → Overview**, **History**, **Delivery Log**, **Snooze**, and
**Resource Incidents**, Pulse displays these system and probe alerts with
plain-language labels: **Monitoring stalled** (`deadman-monitoring-stalled`),
**Watchdog Delivery** (`deadman-delivery`), **Monitoring Interruption**
(`deadman-interruption`), **Watchdog State** (`deadman-state`), and
**Availability Check** (`external-probe-unavailable`). Active system alert cards
in **Alerts → Overview** link straight to the relevant recovery surface:
**Monitoring stalled** links to **Check monitoring progress**, **Watchdog
Delivery** links to **Open external watchdog**
(`/alerts/notifications#external-watchdog`), and **Monitoring Interruption** and
**Watchdog State** link to both **Open external watchdog** and **check
monitoring recovery steps**.

After a restart, **Last interruption** records any monitoring gap of two minutes
or longer, distinguishes a `clean restart` from an `unexpected stop`, and shows
the interruption window in UTC (**Stopped** for a clean restart or **Last known
progress** for an unexpected stop, plus **Restarted**) regardless of browser
time zone so you can match the gap against external logs. Restart-state
checkpoints (`alerts/deadman-state.json`) write off the heartbeat sender path,
so a slow or blocked data volume can delay restart-gap evidence without blocking
external heartbeats or `/fail` signals. If Pulse cannot read or write that
restart record, it raises a warning alert noting that future outage reporting
restarted from a clean baseline or that a later restart may not report the full
monitoring gap, and clears the warning automatically once a later write
succeeds.

When monitoring progress recovers after a stall, **Monitoring stalled** clears
immediately and moves to **Starting** or **Delivery failing** if the recovery
heartbeat fails to deliver rather than staying stuck in **Monitoring stalled**.
Replacing, removing, or saving an invalid watchdog URL clears prior **Last
success** and API `lastAttemptAt` timestamps (and clears prior delivery alerts
on replacement) immediately, while re-saving the same configured URL preserves
its **Last success**. Concurrent shutdown or configuration replacement cancels
superseded watchdog cycles so an in-flight heartbeat cannot overwrite a clean
shutdown record or the new destination's status.

The watchdog ping URL must be an `http://` or `https://` base success URL
(up to 2,048 characters) with no embedded user credentials, URL fragment, or
trailing `/start`, `/fail`, or `/log` suffix. Pulse rejects `localhost`,
`.localhost`, loopback, link-local, unspecified, and the Pulse host's own
network interface addresses both when saving and again after DNS resolution at
dial time, while still allowing a separately hosted LAN watchdog on a private
network. Heartbeat requests use a 10-second timeout, bypass HTTP proxy
environment variables, and do not follow HTTP redirects so the secret ping path
cannot be forwarded to another proxy or origin. `GET /api/alerts/deadman/config`
returns `***REDACTED***` rather than echoing the saved ping URL, and
`GET /api/alerts/deadman/status` omits the URL and its fingerprint. Saving or
clearing the watchdog URL (`PUT /api/alerts/deadman/config`) requires an
organization administrator or an explicit RBAC alerts-write grant.

## Check that DNS answers correctly

Choose the **DNS resolution** protocol (or the **DNS resolver (Pi-hole / AdGuard / Unbound)** preset) to verify that a resolver such as Pi-hole, AdGuard Home, Technitium, or Unbound answers queries correctly.

1. Set **DNS server address** to the DNS server IP or hostname (and **Port** if it listens on a port other than `53`).
2. Set **Query hostname** to a domain the resolver should answer (for example, `example.com` or an internal hostname such as `nas.home.arpa`).
3. Choose the **Record type** (`A`, `AAAA`, `CNAME`, `TXT`, `MX`, `NS`, `SRV`, or `PTR`) and **Transport** (**UDP (default)** or **TCP**).
4. Optionally set **Expected answer (optional)** to verify that at least one returned record matches a specific IP, target host, or TXT substring.

Pulse checks that the resolver returns `NOERROR` with at least one matching record, and records transport reachability separately from DNS answer validation. A timeout or refused socket marks the resolver unreachable, while a `SERVFAIL`, `NXDOMAIN`, empty answer set, or value mismatch records that the resolver answered but failed the DNS check.

Native DNS checks run locally on the Pulse server in Community, and run from remote host agents when **Observation locations** are configured with Pro. No Pulse agent is required on the DNS server itself.

## Verify HTTPS certificates and credentials

For an HTTPS check, **Monitor TLS certificate validity** and **Expiry warning (days)** (default `30`) track certificate expiry on the target.

When an HTTPS check sends stored credentials, custom header values or a request body, Pulse does not send them to an untrusted certificate. The server certificate must be trusted by the checking host or match **Pinned certificate fingerprint (optional)** (a 64-character hexadecimal SHA-256 value, with colons stripped automatically), unless you explicitly enable **Allow an unverified certificate**.

If a test is refused for an untrusted certificate, Pulse reports the **presented certificate SHA-256** without sending stored values. Verify that fingerprint through an independent trusted path before pinning it, rather than turning off certificate verification.

Stored Basic passwords, Bearer tokens, custom header values and request bodies are write-only through the API. Reads report only whether each value is configured. Edits preserve saved values only while the target URL keeps the same scheme, host and port, so changing the target origin requires entering them again rather than replaying stored credentials to another server. Because an assigned observation-location agent receives those values in its signed remote configuration, adding a new observation-location agent to an existing check also requires re-entering the stored request body, credentials and header values (otherwise Pulse refuses the save with HTTP `400` and `http_secrets_reentry_required`).

HTTP response contracts support at most 16 custom request headers. HTTP checks read at most 64 KiB of response headers and truncate stored transport error text to 240 bytes.

## Access and tenant outbound boundaries

Saved availability target management (`GET`/`POST /api/availability-targets`, `GET`/`POST /api/availability-targets/docker-suggestions`, `POST /api/availability-targets/test`, `PUT`/`DELETE /api/availability-targets/{id}`, and `POST /api/availability-targets/{id}/test`) requires organization-admin authority (an instance administrator in the default organization, the selected organization's owner or admin in a non-default organization, or a proxy user with the configured admin role). API tokens require `settings:read` for `GET` reads and `settings:write` for mutations and tests. Reading availability history (`POST /api/availability-history`) requires authentication with `monitoring:read` and retains the caller's token or session authority until the response finishes.

On **Docker → Overview**, the Docker port-check suggestions notice and its background `GET /api/availability-targets/docker-suggestions` poll are active only for non-read-only sessions that can manage Availability checks (browser sessions with Availability access, or API tokens carrying both `settings:read` and `settings:write`, or `*`). Read-only, demo, non-admin, and unscoped token sessions hide the notice and skip polling so they do not trigger `403` requests or offer buttons they cannot apply.

Callers without instance authority (non-default organization owners or admins and organization-bound tokens) are subject to the tenant outbound policy and receive HTTP `403` (`destination_not_allowed`) for disallowed destinations such as loopback, link-local, or cloud metadata and credential endpoints (`169.254.169.0/24`, `169.254.170.0/24`, AWS `fd00:ec2::/64`, GCP `fd20:ce::254`, Alibaba `100.100.100.200`, Oracle `192.0.0.192`, Azure `168.63.129.16`, `metadata.google.internal`, `metadata.goog`), and on hosted Pulse Cloud, private network addresses and shared/special-use internal ranges (`100.64.0.0/10` such as carrier-grade NAT or Tailscale overlays, `192.0.0.0/24`, `198.18.0.0/15`, and `240.0.0.0/4`). This outbound check applies even to checks assigned only to remote host agents, because those checks resume on the Pulse server if external-probe entitlement lapses. **Test now** always probes from the Pulse server regardless of assigned observation locations and enforces the same outbound policy. Deleting a saved target also removes its stored availability history.
