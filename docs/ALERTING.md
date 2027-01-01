# Set up alerting

Pulse can notify you about infrastructure problems without keeping the dashboard
open. Core monitoring and threshold-based alerts are included in Community.
An LLM is optional: [Patrol](AI.md#pulse-patrol) adds scheduled analysis, while
Pro adds investigations and governed fixes.

Start with one resource and one notification destination. A saved rule,
an active incident and a delivered message are three separate things to check.

## Choose what needs attention

Open **Alerts → Thresholds**, choose the platform and resource, and review the
units and inherited defaults before changing a rule. Save Changes, then reload
to confirm the saved value. A resource override takes precedence over its group
default. Turning a metric rule Off leaves its readings visible.

Before writing changes, **Save Changes** validates pending edits across
**Thresholds**, **Schedule → Quiet hours**, and enabled **Notifications**
destinations, covering **Email** (SMTP server, port, and recipients),
**Apprise** (CLI targets and HTTP server URL), and **External watchdog** (ping
URL). If an invalid setting blocks the save, the unsaved-changes bar shows the
validation error with a one-click **Open** jump button to the affected tab and
card (`#quiet-hours`, `#email-notifications`, `#apprise-notifications`, or
`#external-watchdog`). If saving fails on the server, the unsaved-changes bar
keeps a dismissible inline error banner (**Dismiss**) that distinguishes a
partial save (**Thresholds and schedule were saved, but notification
destinations failed to save**) from a full configuration save failure so you
know which settings already landed before retrying.

Changing alert policy (`PUT /api/alerts/config`, `PUT /api/alerts/deadman/config`,
`PUT /api/alerts/intent-policies`, `POST /api/alerts/activate`, and clearing
history with `DELETE /api/alerts/history`) requires an instance administrator,
an organization owner or admin on an org-scoped request, an explicit RBAC
`write` grant on `alerts` (such as the built-in `operator` role), or an API
token with `monitoring:write`. Any signed-in user keeps alert reads and
per-alert triage actions (acknowledge, snooze, clear, and incident notes).

Usage alerts have separate trigger and clear values to avoid repeatedly opening
and closing around one threshold. Evaluation windows and activation or recovery
delays can also apply. See [thresholds and inheritance](CONFIGURATION.md#metric-thresholds-off-and-inheritance)
for the exact semantics. Do not lower a threshold or interrupt a workload just
to make a test alert fire.

### Ask for one alert in your own words

From `v6.12.0`, with [AI turned on](AI.md), you can also write what you want to hear about one VM,
container or machine, for example “tell me if it stops” or “tell me if the disk
goes over 90%”. Open it and choose the **Patrol** tab. Pulse makes these checks
itself, without your AI provider. It works for what Pi-hole, Radarr, Sonarr and
qBittorrent are doing too.

You get an ordinary alert, which quotes your request. The rules under
**Thresholds** don't change it. To stop it, change or remove the request in the
**Patrol** tab. See [what you can ask for](AI.md#tell-patrol-what-to-look-after).

### Wait before a CPU or memory alert fires

Unless you change it, a CPU, memory or temperature reading has to stay above its
trigger for 5 minutes before a new alert fires. Before `v6.12.0`, CPU waited
only 5 seconds.

To make every Proxmox node, or every VM and container, wait longer, open
**Alerts → Thresholds** and find the **Virtualization Hosts** or **VMs &
Containers** table. In its **Global Defaults** row, choose **Show alert delay
settings** (the down arrow). In the **Alert Delay (s)** row that opens, enter
`900` under **CPU %** and **Memory %** for 15 minutes, then choose **Save
Changes**. Do the same in the other table if you want both to wait. The **VMs
& Containers** delay also applies to Docker containers, and the **Docker
Containers** table edits the same setting. An empty field uses the delay
shown in grey: `300` for CPU, memory and temperature and `5` for everything
else, unless a different delay is already saved for the whole type. To go back
to the earlier CPU wait, enter `5`. Typing the grey number leaves the field
empty. The row is also on the phone layout.

That type-wide delay does not hold every memory alert. A memory reading at or
above the critical level, 10 points above the trigger (95% with the default
85% trigger, and never above 99%), still alerts at once. Once a CPU, memory or
temperature alert is open, it clears only after the reading has stayed at or
below its clear value for the same delay. A resource with its own wait,
below, uses that override instead.

Starting in `v6.12.0`, a temperature reading waits out the delay even at the
critical level, so a processor or drive that is hot for a few seconds does not
raise an alert. Heat that stays above the trigger for the whole delay still
does, as a critical alert if the reading is that high. Earlier versions alerted
on the first critical reading.

Starting in `v6.12.0` (not in `v6.10.0` or `v6.11.0`), when a host agent's
reporting lease expires, Pulse treats the silence as a gap in evidence and
restarts pending CPU, memory, and filesystem usage alert runs as well as
active recovery windows without opening or resolving the alert. The first
report after the gap starts a fresh run: an open memory alert needs a full
recovery window (300 seconds by default) of healthy reports after the gap
before it clears, and a pending sustained-for alert cannot fire on the first
breaching report after the gap just because wall-clock time passed during the
silence. Brief pauses shorter than the reporting lease are not treated as gaps.

A machine's alerts stay open while its Pulse agent is silent, because Pulse
cannot see whether the problem has passed. The agent's next report closes those
that have, and removing the agent closes them all. If the agent runs on a
Proxmox node, VM or container, Proxmox's own CPU, memory and disk readings can
close its alerts in the meantime. An alert about a RAID rebuild or an Unraid
parity check closes when the agent goes silent, and the message says that Pulse
cannot tell whether it finished.

The same `v6.12.0` rule applies to Docker containers when their Docker agent's
reporting lease expires. Pulse restarts pending container CPU, memory, and
writable-layer disk runs and active recovery windows without opening or
resolving container alerts, even when Docker host offline alerts are disabled
globally or per host. Container alerts stay open while their Docker host is
offline, because Pulse cannot see whether the problem has passed. The host's
next report closes those that have, and removing the host closes them all.

Pulse raises a critical alert when a Kubernetes cluster stops reporting: once
four reports are overdue (two minutes at the default 30-second interval) and
three checks in a row find it silent. If a machine of the cluster, or the
machine that runs its agent, went silent within five minutes of it, only the
machine's alert opens. If that machine reports again and the cluster does not,
the cluster gets its own alert. The cluster's next report closes the alert.
Removing the cluster closes it too, and that message does not call it a
recovery. Alerts of its pods and nodes stay open in the meantime. Turn this
alert off for all clusters or for one under **Alerts → Thresholds → Kubernetes →
Clusters → Offline Alerts**. A cluster still silent after Pulse restarts also
alerts, until 30 days after its last report.

On Proxmox nodes starting in `v6.12.0` (not in `v6.10.0` or `v6.11.0`), turning
off node offline alerts globally or per node suppresses only offline tracking
and alerts. Pulse still evaluates CPU, memory, disk, and CPU temperature alerts
while the node is online, and still clears active node metric alerts and drops
pending sustained-for runs when the node goes offline or becomes unreachable so
silence during an outage cannot satisfy a delay when the node returns.

To filter short bursts on one Proxmox node, VM or container, open **Alerts →
Thresholds → Alert delays and exceptions** and choose **Configure policies**. Under
**Per-resource override and preview**, select the resource named in the alert.
Choose **CPU threshold** or **Memory threshold**, enter `900` in **Wait before alerting
(seconds)** for 15 minutes, then choose **Save override**. Save each signal
separately. Use **Preview current policy** to check the saved grace. If the
alert names a linked machine rather than its Proxmox node, select that machine.

The override sets how long the evaluated reading must stay at or above the
trigger before a new alert can fire. It replaces the inherited delay for that
resource and signal, not the trigger percentage. It also holds memory readings
at the critical level, and the alert clears as soon as the reading reaches its
clear value. **CPU averaging** changes the reading Pulse compares with the
threshold. It does not set a 15-minute wait. Leave the grace field blank and
save to inherit the delay again.

In **Alerts → Thresholds → Alert delays and exceptions → Configure policies**, **Stay quiet during maintenance
or when expected offline** defaults to on
(`honorOperatorState=true`), and default fields inherit field by field from
global defaults through guest type defaults. Under **Per-resource override and
preview**, **Saved resource overrides** lists every saved per-resource
override, including custom signals and targets marked **Not in current
inventory** (such as machine disks, sensors, or removed resources), so you can
choose **Edit** to inspect or change it, or **Remove override** and **Confirm
remove** to delete it. **Preview current policy** always evaluates the saved
policy, and Pulse warns when unsaved default or override edits have not been
saved yet. The preview displays where the effective grace, operator-state
handling, and backup deferral came from (`built-in default`, `global default`,
`<type> default`, `resource override`, or `legacy timing rule`) alongside active
operator-state and backup contexts. Preview is available for listed resources,
not machine disks or sensors. Accounts without alert-policy write permission can
still inspect saved defaults and **Saved resource overrides** and run **Preview
current policy**, while **Save defaults**, **Save override**, and **Remove
override** are hidden.

### Built-in provider health alerts

Some provider health conditions raise alerts automatically while alerting is
enabled, even though they do not appear as configurable rows under
**Alerts → Thresholds**.

For Ceph clusters monitored through Proxmox or a host agent, `HEALTH_WARN`
opens a warning alert and `HEALTH_ERR` opens a critical alert after two
consecutive degraded observations. The alert clears after two consecutive
`HEALTH_OK` observations, and its message includes the active Ceph health check
codes and summaries reported by the cluster. These alerts use normal alert
history, acknowledgement, snooze, quiet hours and notification routing, subject
to each destination's minimum severity. Because built-in Ceph cluster health
alerts carry no resource tags, destinations with a tag filter will not match
them. Only Ceph pool capacity thresholds are configured under
**Alerts → Thresholds**.

For Proxmox VE replication jobs, Pulse opens a warning alert when a job has
failed twice in a row. One failed run does not alert. The alert is on the
replicated guest, one per job, and says how many runs failed, when the last good
sync was and what Proxmox reported. It clears after a good sync, or when the job
is disabled or deleted. Turning off alerts for the guest, or for all guests,
turns this one off too, and `pulse-no-alerts` and `pulse-monitor-only` tags
apply. Pulse does not alert on a job that is late but not failing. See
[Proxmox replication freshness](RECOVERY.md#proxmox-replication-freshness).

For Linux `md` RAID arrays reported by a host agent, Pulse raises a critical
alert when an array is degraded, has failed devices, is missing required active
members, or enters a faulted, offline, removed, or unavailable state, and a
warning alert while an array is rebuilding or reshaping. Routine checks and
resyncs do not raise an alert, and vendor-managed internal system arrays
(Synology `md0`/`md1` and QNAP `md9`/`md13`) are excluded. See
[RAID array is degraded with a spare](TROUBLESHOOTING.md#raid-array-is-degraded-with-a-spare)
when verifying required versus total device counts.

When you retire a Linux `md` array from a still-reporting host, Pulse clears
its active RAID alert (whether acknowledged or not) once the host agent sends
three consecutive complete `/proc/mdstat` inventories that omit that array. An
incomplete read or an older host agent that does not report complete RAID
inventory (`raidInventoryComplete`) keeps every active RAID alert open and
restarts the count, so a failed collection never looks like recovery. Automatic
retirement cleanup requires both the Pulse server and the host agent to be
updated (releases before `v6.12.0`, including `v6.11.0`, do not include it).
On earlier releases or older agents, once you have confirmed the array is gone,
clear the stuck alert with `POST /api/alerts/clear` and
`{"alertIdentifier":"<alert-id>"}` using an API token with `monitoring:write`.

## Choose where notifications go

A new install finds problems but sends no messages until you turn that on. While
nothing is set up to receive them, choose **Set up where alerts go** on **Alerts
→ Overview**. Three steps pick a place (Discord, Telegram, ntfy, Slack,
Pushover, Gotify or email), send a test message, and turn alerts on. Nothing is
saved before the last step.

Open **Alerts → Notifications** to change these later, or to configure email or a webhook destination,
including supported chat and notification services. Check that notifications
and the destination are enabled. For ordinary firing alerts, the destination's
minimum severity and resource-tag filter must both match.

Use **Critical alerts only** for an urgent channel and **Warning alerts only**
(`"warning-only"` in the API, starting in `v6.12.0`, not in `v6.10.0` or
`v6.11.0`) for a review-later channel when you want to keep warning and critical
notifications separate. A warning that later escalates to critical is not
re-sent to a warning-only destination, while recovery still follows the
destination that received the original warning. See
[severity and tag routing](CONFIGURATION.md#destination-severity-and-tag-routing)
for all four severity options.

Use the destination's Test to check its connection. A successful Test sends
directly and bypasses normal alert routing, schedules and the persistent
delivery queue. It does not prove that an ordinary incident will reach you.

For an incident that occurs naturally, check all three steps:

1. In **Alerts → Overview**, find the resource, incident and current reading.
2. In **Alerts → Notifications**, inspect **Recent delivery activity** for the
   matching destination. Distinguish a policy hold from a failed delivery.
3. Confirm that the intended recipient received the message. Provider
   acceptance alone does not establish receipt or that a person read it.

TLS certificate trust, expiry, hostname, and HTTP-on-HTTPS errors stop
immediately as terminal failures across email, webhook, and Apprise
destinations instead of retrying across the delivery queue or SMTP retry
budget. Fix the server certificate or TLS settings rather than disabling
verification. Email and webhook destinations do not provide a Skip TLS Verify
toggle.

To customize how alert emails appear, expand **Show advanced options** in the
email settings form to open **Email branding & subject**. You can set a
**Subject prefix** (up to 64 characters, default `[Pulse Alert]`), a
**Brand name** (up to 80 characters, default `Pulse Monitoring`), and an
optional plain-text **Footer note** (up to 240 characters). Pulse strips line
breaks and control characters, collapses extra whitespace, and HTML-escapes
those fields across single, grouped, resolved, and **Send test email**
messages. Leave a field blank to restore the default. Raw HTML and custom email
template files are not supported. Editing email branding fields does not change
the email destination continuity fingerprint.

Saved SMTP passwords and Apprise API keys are write-only and stay preserved
only while editing the same destination. Changing the SMTP server host or port,
or turning off TLS or STARTTLS encryption on an encrypted SMTP configuration,
requires entering the SMTP password again for both saving and **Send test
email**. Changing the Apprise server origin or turning off its certificate
check requires entering the Apprise API key again for both saving and testing.
A blank SMTP server host is refused as a configuration error instead of dialing
loopback. Before v6.10.0 a blank server reached a mail relay listening on the
Pulse host itself on the configured port (for example Postfix). Those deliveries now
dead-letter with the **configuration** class. To keep relaying through a local
mail server, enter `127.0.0.1` or `localhost` as the SMTP server explicitly.
Single-tenant installs and instance administrators can save a loopback SMTP
server. Organization administrators on a multi-tenant install are refused it
under the tenant outbound policy.
While email notifications are on, **Alerts → Notifications** marks a
blank **SMTP server** and will not save until you enter one, choose an email
provider, or turn email off. Choosing a provider fills in its server.

In **Alerts → Notifications**, Pulse checks email settings inline before saving
or enabling **Send test email**. **SMTP server** expects only a hostname or IP
address without a protocol, port, or IPv6 square brackets (offering a one-click
**Use `<host>`** or **Use `<host>` (port `<port>`)** fix), **SMTP port** must
be between `1` and `65535`, and common port/security mismatches show one-click
fixes (**Switch to STARTTLS** or **Enable STARTTLS** on port `587`, **Set
security to TLS/SSL** on port `465`, and **Switch to None** on port `25` with
implicit TLS). **From address** requires a single valid email address (such as
`alerts@example.com` or `Pulse <alerts@example.com>`, including single-label
internal domains) and rejects blank or multiple addresses. **Recipients (one
per line)** flags comma-, semicolon-, or space-separated entries on one line
with a one-click **Split onto separate lines** fix, identifies malformed
addresses by line number, and falls back to **From address** when left empty.
If a password is already saved, changing **SMTP server** or **SMTP port** or
turning off TLS/STARTTLS encryption flags **Password / API key** inline until
you enter it again.

When using Apprise CLI mode, Pulse passes the alert body over standard input
with NUL bytes removed and truncates the CLI title argument to one line (at
most 1024 bytes) so unusual resource names cannot break grouped deliveries.
Pulse always runs `apprise` from `PATH` (ignoring custom CLI binary paths) and
discards any configured target starting with `-` so it cannot be parsed as a
CLI flag. Across both Apprise CLI and HTTP modes, the delivery timeout defaults
to **15 seconds** and is clamped between **5 and 120 seconds**. Apprise HTTP mode uses the same DNS-pinned, non-proxied HTTP transport and
private-IP allowlist as alert webhooks and ignores `HTTP_PROXY` and
`HTTPS_PROXY`. Both alert webhooks and Apprise HTTP endpoints enforce the
shared cloud metadata and credential endpoint floor (`169.254.169.0/24`,
`169.254.170.0/24`, `fd00:ec2::/64`, `fd20:ce::254`, `100.100.100.200`,
`192.0.0.192`, `168.63.129.16`, `metadata.google.internal`, `metadata.goog`,
and IPv6 transition forms) ahead of **Allowed Private IP Ranges for Webhooks**
at both URL validation and dial time.

In Apprise HTTP mode, enter the Apprise server's base URL (for example
`https://apprise.example.com`) rather than `/notify`. Pulse appends `/notify`
automatically, or `/notify/{configKey}` when **Config key** is set, and sends
the **API key** in the configured header (`X-API-KEY` by default). Embedded
URL credentials (`URL userinfo is not allowed`), query strings or fragments
(`base URL must not include query or fragment`), and non-local paths
(`base URL path must be host-local`) are rejected as configuration problems.
Alert severity maps automatically to Apprise notification types (`failure` for
critical, `warning` for warning, and `info` for info or resolved alerts).

When the Apprise server reports that it could not reach a target (HTTP 424),
Pulse tries again. With one target it uses its ordinary retries. With several
targets or a **Config key** it makes at most two more attempts, a minute apart,
because targets that already got the message get it again. HTTP 204 means that
Apprise had nothing to send to, for example because of a mistyped **Config
key**. Pulse shows it as a configuration problem.

In **Alerts → Notifications**, Pulse checks Apprise settings inline before
saving or sending a test. When Apprise is enabled, saving is blocked if CLI
**Delivery targets** or the HTTP **Server URL** are blank, or if changing the
**Server URL** origin or turning on **Allow self-signed certificates** leaves a
saved **API key** blank. For HTTP **Server URL** mistakes, Pulse offers
one-click fixes (**Add https://** for a missing scheme, **Remove query**,
**Remove fragment**, or **Remove query & fragment** for query or `#fragment`
suffixes, and **Use base URL** for a trailing `/notify`), warns when a
`/notify/<config key>` path should be split into **Config key**, and warns when
an `https://` numeric IP address is used with **Allow self-signed certificates**
off.

Because Apprise URLs and server responses can echo tokens, API keys, config
keys, or alert bodies, Pulse replaces the server URL with `[Apprise endpoint]`
in delivery diagnostics and withholds raw CLI stdout/stderr and HTTP response
bodies. **Recent delivery activity** reports structured causes instead, such
as `executable file not found in PATH`, `exit status N (output withheld)`,
`authentication failed`, `request rejected`, or `private networks are not
allowed by default`. To inspect the underlying provider error without exposing
credentials, check your Apprise HTTP server's own logs or test the target URL
privately with `apprise` on the Pulse host.

Managing notification destinations and rehearsals (`/api/notifications/*`)
requires an instance administrator or an organization owner or admin in a
signed-in session, or an instance-wide (unbound or `default`-bound) API token
with `settings:write` (`settings:read` for reads) for the `default`
organization. API tokens bound to a non-default organization are refused with
HTTP `403`, and instance-wide API tokens cannot access non-default
organizations via `X-Pulse-Org-ID`, so manage non-default organizations'
destinations in a signed-in session. Saving or testing new Apprise CLI targets
also requires an instance administrator (non-instance organization owners and
admins receive HTTP `403` and should configure Apprise through an HTTP API
server instead).

Email delivery enforces a local SMTP send rate limit defaulting to **60 emails
per minute** when unset. When a burst fills that minute, the delivery stops with
`rate_limited` and the queue sends it again when the next minute starts,
rather than spending its retries within the same minute. Pulse negotiates `AUTH PLAIN` and falls back to
`AUTH LOGIN` for mail servers (such as Microsoft 365) that advertise only
`LOGIN`. Starting in `v6.12.0`, Pulse also sends a valid ASCII FQDN in `EHLO`
(the host's FQDN, the configured **From** address domain, or `pulse.local`
instead of `localhost`), emits collision-free FQDN `Message-ID` headers aligned
with the sender domain, and recognises legacy `AUTH=PLAIN` and `AUTH=LOGIN`
`EHLO` advertisements. Incident emails for the same alert occurrence share a
deterministic RFC 5322 thread ID in `In-Reply-To` and `References` so mail
clients group firing, reminder, and recovery messages together, while keeping a
distinct `Message-ID` on each message so providers do not drop reminders as
duplicates.

Across queued email, webhook, and Apprise destinations, when a later live alert
or recovery succeeds for the exact same saved destination configuration, Pulse
automatically re-queues up to 25 recent (24-hour) retryable retained failures
for that destination once, subject to a five-minute cooldown per destination.
Authentication, configuration, rejected, and TLS failures, edited destinations,
rehearsals, and deliveries older than 24 hours are not automatically re-queued,
and a successful **Test** send does not trigger this recovery.

### Read delivery health and status banners

Open **Alerts → Overview** to check delivery. **Review delivery activity**
takes you to the affected destinations in **Alerts → Notifications**.

- **Notification delivery needs attention:** The log moves above your destinations.
  If Pulse is still trying, check the error beside each **Retrying** entry in
  **Recent delivery activity**. Those messages need no manual retry.

  If other entries could hide a current failure, the log opens on
  **Failures & retries** (**Failures** on phones). Current failures come
  first. Select **All** for the full history, newest first. If the list
  contains only failures, switch between **Active first** and **Newest first**.

  Select a cause in **Failure causes (last 7 days)** to filter the list.
  On a small screen the label is **Last 7 days**.
  The warning counts failures over that period, most frequent first. The
  **All causes** menu counts only attempts in the log. Without a warning,
  selecting a cause shows its troubleshooting advice below the filters.
  Choose a name under **All destinations** to narrow the list further.
  Deleted webhooks share **Removed webhook**.

  The first failure shows what to check. If several entries need the same fix,
  open **Technical details** on any repeat for the advice and error.
  When settings are available, rows for turned-off destinations show a
  **Disabled** badge, rows for deleted webhooks show a **Removed** badge, and
  failing or retrying rows for existing destinations include **Open settings**
  to jump straight to that Email, Apprise, or webhook card. If destination
  settings failed to load, Pulse omits those **Disabled**/**Removed** badges
  and **Open settings** links rather than mislabelling destinations or jumping
  to hidden editors.

  **Delivery details** shows nonzero queue counts (**Failed**, **Retries
  stopped**, **Queued**, **Sending**, and **Sent**). In Notifications it also
  explains each cause. **Not retried** marks causes that need a fix before
  another attempt. Expand the note below the log to see how long Pulse keeps
  records. **Sent** means Pulse sent the message. Only the destination can
  confirm arrival. Test messages skip this log.

  **Sent to some** means the mail server refused at least one address.
  Pulse won’t resend the message. Under **Email**, send a test and open
  **Technical details** if the server still refuses an address.
  Pulse sends recoveries only to addresses the server accepted for
  the alert or a reminder.

  If you edit a destination, save it, send one **Test**, and check that it
  arrives at the intended destination. The test uses your current settings.
  Retained deliveries still use the settings saved when they were queued.

  **Retry** and **Dismiss** apply to all retained failures, even with a filter.
  **Retry retained deliveries** re-queues all retained failures with a fresh
  retry budget. Use it only if the original destinations and settings are
  still appropriate, such as after a temporary outage. A destination that
  already accepted a delivery may receive it twice.
  **Dismiss retained failures** removes those failures from the warning
  without resending them or deleting delivery history. Other retries continue
  and the warning stays open while they still need attention. Pulse removes
  expired records hourly after their retention limit.

  The warning covers **Failed** (retained for 7 days) and **Retries stopped**
  (dead-lettered, retained for 30 days). It also appears after four failures
  for one delivery, or four failures across outstanding deliveries to one
  destination over two minutes. The first few retries do not trigger this warning.

  Because the notification queue is shared across the
  instance, retrying or dismissing retained failures (`/api/notifications/terminal-failures/*`) and
  reading or managing the dead-letter queue (`/api/notifications/dlq*`,
  `/api/notifications/queue/stats`) require an instance administrator (or an
  instance-wide API token with `settings:write`, or `settings:read` for queue
  reads, never an organization-bound token).
- **Notification delivery status is unavailable:** Appears when Pulse cannot
  verify the notification queue or load saved notification settings (for
  example, configuration load errors, storage bootstrap errors, unsettled
  storage writes, or unavailable alert occurrence state). Unavailable status is
  not healthy: Pulse hides non-terminal queue counts and 7-day failure-cause
  breakdowns so stale counts are not misread as current, while keeping any
  known retained terminal failure counts visible for retry or dismissal. Check
  server storage and logs, then select **Refresh delivery status**. In
  Notifications, **Refresh** updates the warning and activity together.
- **Notifications are paused:** Appears on **Alerts → Overview** and
  **Alerts → Notifications** when alerts are switched off, delivery is snoozed,
  or delivery is turned off, with **Turn on delivery** (and **Set up where
  alerts go** on Overview). While no destination is enabled, Overview offers
  only the setup steps. **Test** messages bypass this pause, so a passing
  test warns while delivery is paused and does not mean live alerts are getting
  through.
- **No notification destinations enabled:** Appears on **Alerts → Overview**
  when delivery is active with zero enabled channels, with **Set up alerts** to
  open the setup steps (dismissible for the current session).
- **Notification settings load error:** On **Alerts → Notifications**, if saved
  notification or webhook settings fail to load, destination details and
  controls stay hidden until **Retry** succeeds so saved settings cannot be
  overwritten blind.

Read-only or demo sessions still see truthful delivery-health, paused, and
no-destinations status banners on **Alerts → Overview**. Sessions that cannot
read notification health (API tokens without `settings:read` or
`settings:write`, and browser users who are neither an instance administrator
nor an organization owner or admin) skip the delivery-health check instead of
showing a false **Notification delivery status is unavailable** warning. They
still see the paused banner and any **Notification Delivery** alerts.
Configuration links (**Review delivery activity**, **Set up where alerts go**,
and **Set up alerts**) and the **Notifications** tab require a writable
session with `settings:read` and, for browser sessions, instance-administrator
or organization owner/admin authority (`RequireOrgManager`). Inside **Alerts →
Notifications**, interactive edits and tests are split by backend write scope
while keeping saved destinations, delivery health/logs, and rehearsal results
readable. Changing webhooks, email, or Apprise destinations and running tests
or rehearsals require `settings:write` (with `RequireOrgManager`). Changing the
**External watchdog** requires alert-policy write (`monitoring:write`), and
changing **Mobile push** requires an instance-administrator session with
`settings:write`. When a session can open the tab but lacks one or both write
scopes, Pulse shows an inline notice naming the required scope and disables
only the affected mutation controls. The **Thresholds** and **Schedule** tabs,
**Turn on delivery**, the **Send notifications** switch, and clearing
**Alerts → History** follow alert-policy write authority
(`settingsCapabilities.alertPolicyWrite` on `/api/security/status`): they admit
instance administrators, organization owners or admins, browser/proxy users
holding an explicit RBAC `write` grant on `alerts` (such as the built-in
`operator` role), and API tokens with `monitoring:write` (with the
**Thresholds** and **Schedule** tabs also requiring `settings:read` for scoped
API tokens). Non-admin RBAC alert operators save threshold and schedule changes
through `PUT /api/alerts/config` without reading or writing
`/api/notifications/*`, and existing escalation targets are preserved on
**Schedule** while destination details stay restricted. When a session can open
**Alerts → Thresholds** or **Alerts → Schedule** without alert-policy write
capability, Pulse shows an inline notice that distinguishes a read-only session
from one missing `monitoring:write`. Saved thresholds, **Alert Delay (s)**
disclosure panels, overrides, notes, and schedule settings stay readable while
inputs, tag filters, **Reset to factory defaults**, bulk-edit controls, row
Edit/Timer/Revert actions, pair-validation quick-fix buttons, and schedule
controls are disabled or hidden. When **Review delivery
activity** is unavailable, the delivery summary asks you to contact an
administrator instead. **Retry retained deliveries** and **Dismiss retained
failures** require a writable instance-administrator session (or instance-wide
API token) with `settings:write`, so organization owners and admins see delivery
status without those controls.

#### What each failure cause means

Pulse retries **Connectivity failure**, **Rate limited**, **Destination server
error** and **Delivery unconfirmed** on its own. The other four causes stop
automatic retries. Fix the cause, then follow the
[retained-failure recovery steps](TROUBLESHOOTING.md#recover-retained-delivery-failures)
before deciding whether to retry.

- **Authentication failure:** the destination refused the credentials, token or
  SMTP login. Check them in the destination form.
- **Configuration problem:** Pulse could not build or send the request as
  configured, for example a missing field, a blank **SMTP server**, a malformed
  URL, an Apprise HTTP base URL with embedded credentials or query parameters,
  or a missing Apprise CLI (`executable file not found in PATH`). Since `v6.10.0`, Pulse refuses a blank SMTP
  server instead of dialing loopback, so enter `127.0.0.1` or `localhost`
  explicitly for a local mail relay. A webhook or Apprise HTTP server on your
  own network also lands here,
  because Pulse blocks private addresses by default. To allow one, add its
  address or range, such as `192.168.1.0/24`, to **Allowed Private IP Ranges
  for Webhooks** under **Settings → System → Network → Webhook Security**, then
  save. For a receiver on the Pulse machine itself, add `127.0.0.1`. The
  [Webhooks guide](WEBHOOKS.md) covers `::1` and Docker. Cloud metadata
  addresses stay blocked. Even if you allowlist a covering private or
  link-local range, Pulse refuses cloud metadata and credential endpoints at
  both URL validation and dial time. A cross-origin redirect on a webhook or
  Apprise HTTP endpoint (such as an `http://` URL behind a reverse proxy
  redirecting to `https://`, or redirecting to another host or port) also fails
  here immediately as a configuration problem. Update the saved destination to
  its final `https://` URL instead of relying on a redirect.
- **Rejected by destination:** for **Sender refused**, use a From address
  your mail server allows. For **Recipient refused**, check the addresses
  and sending permissions. If the server disconnects after refusing an
  address, Pulse retries the others. For **Message refused**, check size
  and content limits. For HTTP 400 or 404, check the URL and any custom template.
  For Discord HTTP 400
  failures from empty embed fields (such as system alerts without a node) or
  oversized grouped messages, see
  [Discord embed limits and long messages](WEBHOOKS.md#discord-embed-limits-and-long-messages).
  For Pushover HTTP 400 failures from `device`, `timestamp`, 1,024-character
  limits, or emergency `priority: 2` `retry`/`expire` rules, see
  [Pushover payload limits and emergency priority](WEBHOOKS.md#pushover-payload-limits-and-emergency-priority).
  For Slack HTTP 400 (`invalid_blocks` or `no_text`) failures from empty text
  objects or Block Kit limits, see
  [Slack Block Kit limits and long messages](WEBHOOKS.md#slack-block-kit-limits-and-long-messages).
  For PagerDuty HTTP 400 failures from `payload.summary`, `payload.source`,
  `dedup_key`, or invalid `client_url`/`links` URLs, see
  [PagerDuty Events API v2 limits and deduplication](WEBHOOKS.md#pagerduty-events-api-v2-limits-and-deduplication).
  For Telegram HTTP 400 formatting or 4,096-character limit errors, see
  [Telegram formatting and long messages](WEBHOOKS.md#telegram-formatting-and-long-messages).
  For ntfy 4,096-byte message-limit rejections or file-attachment fallbacks,
  see [ntfy message size limit](WEBHOOKS.md#ntfy-message-size-limit).
- **TLS failure:** certificate trust, expiry or hostname did not match, or an
  `https://` URL reached a plain HTTP server.
- **Connectivity failure** includes failed name lookups, refusals and timeouts.
  Check the server name, DNS and port from the Pulse server or container.
  If the attempt says **No complete reply**, check for the message before
  retrying. It may have arrived.
- **Rate limited:** either the destination provider asked Pulse to slow down, or
  the delivery hit Pulse's own local per-minute send cap (**60 emails per
  minute** by default for SMTP, or **10 requests per minute** per webhook URL).
  Queued SMTP bursts past the local cap defer to the one-minute window reset
  (rounded up to a whole second), and webhooks retry through the queue. Repeated
  manual tests and retries still make provider throttling worse.
- **Destination server error:** the destination reported its own fault, such
  as an HTTP 5xx or a temporary SMTP 4xx reply.
- For **Delivery unconfirmed**, open **Technical details** in **Recent delivery
  activity**. A mail server can accept an email and lose the reply. Check the
  inbox before retrying. For any destination, **Sent later** with
  **Possible duplicate** means the retry succeeded. You may receive two copies.

### Read inline destination test results

In **Alerts → Notifications**, test email, Apprise or a webhook. The result
stays beside the destination until you dismiss it or test again.

- **Test passed** means the destination accepted the test. For email, check
  your inbox.
- **Sent to some** means the server accepted only part of the list. Open
  **Technical details** to find the refused addresses.
- **Test sent, delivery paused** means only tests can go out. Select **Turn on
  delivery** at the top of the page or ask an administrator. The warning
  clears when delivery resumes.
- **Test failed** shows what to check. Open **Technical details** to copy
  the server response. There, **Not retried** marks a cause you need to fix
  first. If Pulse cannot identify the cause, it shows the error directly.
  For **Name lookup failed**, check the hostname and DNS from Pulse.
  For **Connection refused**, check the service and port. If Pulse got
  **No complete reply**, look for the message before testing again.
  For **Delivery unconfirmed**, check your inbox first.

Editing a setting clears a successful result. A failure stays visible with
**Settings changed since this test. Send another test to verify.** Select
**Dismiss** to close it.

Each email test makes one attempt. Use **Delivery rehearsal** below to check
saved routing, retries and recovery.

### Rehearse the saved delivery path

In **Alerts → Notifications**, save or discard your edits, then expand
**Rehearse alert delivery**. Pulse uses your saved email, webhook and
Apprise settings.

1. Choose a severity and optional comma-separated routing tags, then select
   **Send rehearsal alert**. The message is clearly labelled as a rehearsal.
2. Check each destination under **Delivery results**.

   - **Passed** means the destination accepted the alert.
   - For **Failed**, read the cause next to the destination.
     A refused retry can follow a lost reply.
     Check for the message before trying again.
   - **Sent to some** counts as a partial send. Pulse skips refused
     addresses when it sends the recovery.
   - **Not retried** means a permanent error stopped delivery on the first attempt.
   - **Suppressed** means a rule blocked delivery or the rehearsal ended
     before a retry. Open **Delivery details** for the cause.
   - **Pending** and **Deferred** include grouping, quiet hours and retries.
     **Unavailable** means the result is unknown.

   When Pulse can read your settings, it marks destinations that are
   **Disabled** or **Removed**. Use **Open settings** to fix a destination
   that still exists.

3. Check your inbox or service, then select **Send recovery and finish**.
   Pulse cancels pending alerts. Only destinations that accepted this alert
   can receive a recovery, subject to your recovery settings. The report
   adds a **Recovery delivery** summary line.

Rehearsals follow your routing, grouping and quiet hours for performance
alerts, including critical alerts. They share rate limits and retries with
real alerts. Retries and stopped deliveries affect delivery health.
**Rehearse alert delivery** shows failures and partial sends even when closed.
Check **Recent delivery activity** for each attempt. Expand **Delivery
details** for the error and next eligible check.

The sample creates no incident. It skips detection, acknowledgement,
maintenance, push notifications and the external watchdog. If Pulse cannot
queue a message, it skips that delivery.

Finish the current rehearsal before starting another. If a request times
out, refresh or retry the same request. Starting over can send a second
alert. Pulse shows up to 20 results from the past seven days, including
after a restart. After seven days, any remaining deliveries stop.

If the Test succeeds but the incident does not arrive, follow
[missing alert notifications](TROUBLESHOOTING.md#test-succeeds-but-real-alerts-are-missing)
and [severity and tag routing](CONFIGURATION.md#destination-severity-and-tag-routing).

## Control reminders and handle an incident

**Alerts → Schedule** controls delivery timing. A cooldown sets the minimum
interval before an ordinary reminder, not a guaranteed delivery time. Turning
cooldown Off stops ordinary reminders for that occurrence after its first
notification. It does not turn off monitoring or initial delivery.

Only alerts about a measured value, such as CPU, memory, disk usage or
temperature, send reminders. Other alerts, such as a degraded RAID array or a host
that is offline, are sent once when they start and again if they turn critical. To
hear about those more than once, add levels under **Alert escalation**.

A repeat says what it is. Its heading or subject starts with **Reminder** when that
destination already got a message about the alert, and with **Escalated** when an
escalation level sent it. An alert that is more serious than the destination was
told before has neither, because that is news. A group that contains a new alert
keeps its normal heading and marks the older alerts in its list. PagerDuty and
generic webhooks carry a `reason` field instead. HaloPSA and ConnectWise say it in
the ticket description. A custom webhook template shows it only if you add
`{{.Reason}}`, except for the title that Pulse sets on ntfy messages.

In **Alerts → Schedule → Alert escalation**, each level checks its selected
destinations and warns when a level would not deliver, including legacy
channel targets with no configured destinations, levels whose selected
destinations are all **disabled** or **removed**, and active levels still
referencing a removed destination. Each warning offers direct recovery actions
(**Use enabled destinations**, **Remove unavailable**, and **Open
Notifications**), and **Add Escalation Level** defaults to currently enabled
destinations when any exist. While destination settings are loading, cannot be
loaded, or are restricted by role, Pulse preserves existing escalation targets
instead of showing false unavailable warnings.

In **Alerts → Overview**:

| Action | What it means |
| --- | --- |
| Acknowledge | Marks the incident as seen and suppresses further firing, escalation and recovery notifications while acknowledged. Monitoring continues. If the same problem returns within 5 minutes of clearing, it is still acknowledged. Later it is a new alert. |
| Snooze | Pauses that incident's notifications and escalation until the selected time. Monitoring can still detect recovery. |
| Unacknowledge or Resume | Removes the corresponding hold. A message that was waiting, or a rise to critical that happened meanwhile, is sent if the alert is still open. Other delivery policies still apply. Escalation starts counting again from this moment. |

Use **Show acknowledged** to inspect acknowledged incidents. An incident hidden
from the default list has not necessarily recovered. These actions do not
repair a workload or retry a failed notification.

Read-only or demo sessions and API-token sessions without `monitoring:write`
keep read access and direct one-click **Timeline** inspection on active alerts,
while mutation controls (Acknowledge, Snooze, Clear, incident notes,
per-resource monitoring-policy actions, clearing **Alerts → History**, and
Maintenance Verification write actions) stay hidden unless the session is
writable and carries `monitoring:write`. Alert-configuration links from active
alert cards also require `settings:read`. If loading a resource's monitoring
policy fails from an active alert card, the popover shows an inline error with
**Retry**.

Snooze preset expiries, **Alerts → History** time ranges, active-row durations,
frequency-chart windows, held delivery-activity lookbacks (7 days), and alert
observation-window checks all measure time against the Pulse server's wall
clock rather than raw browser time. Maintenance-window defaults under
**Operator overrides**, acknowledgement times and External watchdog heartbeat
freshness (`No recent heartbeat`) do too. A wrong clock on your computer
therefore cannot submit an already-expired snooze or maintenance window, or drop
recent incidents from **Alerts → History**. Only the External watchdog's
`Status read overdue` uses the local clock, because it measures time since your
browser last read the status.

Quiet hours are also delivery controls. Non-critical notifications are held;
critical notifications remain eligible unless you explicitly suppress their
categories. See [quiet hours](CONFIGURATION.md#quiet-hours-and-notification-holds)
and [incident actions](CONFIGURATION.md#acknowledge-and-snooze-existing-alerts)
before relying on a hold during maintenance.

Resource maintenance is separate and lives under **Operator overrides** in a
resource's details drawer, where you can set a one-off or recurring window.
**This resource only** pauses alerts on that exact resource without inheriting
to child workloads. **This resource and descendants** covers the resource and
everything under it, including resources added later (such as Proxmox VMs and
containers under a node, PBS datastores, and Docker containers running on a
covered host or linked Proxmox VM/node), silencing alerts and dismissing new
Patrol findings while monitoring continues. Pulse preserves descendant
maintenance suppression across startup polls if rebooting a host restarts Pulse
itself.

A Proxmox VM or container and the Pulse agent running inside it count as one
machine here. Maintenance set on that agent also holds the guest's own alerts,
such as the one for being powered off.

Pulse also follows Proxmox's own maintenance mode. When you put a cluster node into
maintenance with `ha-manager crm-command node-maintenance enable <node>`, Pulse marks
it **Maintenance** in the Proxmox node list and pauses that node's alerts and new
Patrol findings until Proxmox ends maintenance. Its guests keep alerting. If Pulse
cannot read the state from Proxmox for 15 minutes, the node's alerts resume.

Per-resource monitoring modes (**Normal monitoring**, **Expected offline**,
**Mute all attention**, and **Retire from monitoring**) also live in the
resource's **Manage** tab under **Operator overrides**. If you mute a resource
from an active alert card and want to resume alerts later, you can restore
**Normal monitoring** directly or through the drawer:

- In **Alerts → Thresholds → Alert delays and exceptions → Configure policies →
  Per-resource override and preview**, selecting a resource whose monitoring is
  not normal shows a **Resource monitoring mode:** banner (**Alerts muted**,
  **Expected offline**, or **Retired**). For **Alerts muted** or **Expected
  offline**, choose **Resume normal monitoring** to restore **Normal
  monitoring** while keeping other saved operator overrides (such as maintenance
  windows, criticality, notes, or remediation policy). **Maintenance
  and muting** above that banner only chooses whether alert policy evaluation
  honours or ignores a resource's muted state for that signal. It does not
  change the resource's own monitoring mode.
- For a Proxmox Backup Server under **Proxmox → Backups → Backup servers**, a
  non-normal server header shows an **Alerts muted**, **Expected offline**, or
  **Retired** badge, with a **Resume monitoring** button beside **Alerts
  muted** and **Expected offline** to restore **Normal monitoring** without
  clearing unrelated overrides. To inspect all overrides or restore a **Retired**
  API-only Proxmox Backup Server, click one of its datastore rows under
  **Backup servers** (or the server row if it has no datastores), choose **Show
  server**, and open the **Manage** tab.
- In any resource's detail drawer, switch to **Manage**, set **Monitoring**
  back to **Normal monitoring** (or restore **Active** lifecycle for a retired
  resource), and choose **Save overrides** (or **Clear all overrides** to
  remove all operator overrides on that resource).

## Confirm recovery separately

Inspect fresh readings and the incident in **Overview** or **History**. A
disabled rule or missing reading is not measured recovery. In **Alerts →
History**, alerts that close without their underlying condition clearing never
display as `resolved`. They carry distinct **moved to agent**, **runtime
muted**, or **closed** badges alongside their non-recovery explanation so an
agent handoff or muted container runtime is not mistaken for measured recovery.
In **Alerts → Overview**, active Pulse system and availability alert cards show
plain-language labels (**Monitoring stalled**, **Watchdog Delivery**,
**Monitoring Interruption**, **Watchdog State**, **Notification Delivery**,
**Backup Evaluation**, **Metrics Persistence**, and **Availability Check**) with
direct recovery links and route resource links straight to their owning platform
tab or resource.

When recovery notifications are enabled, a destination needs a successful
firing-delivery record for that same occurrence to receive an eligible recovery
message. Each destination's recovery notification keeps the severity level from
the firing notification that destination actually received, even if a metric
alert stepped down from critical to warning before clearing. If an external
automation pairs firing and recovery webhooks, match on the alert `ID` rather
than relying on severity alone. Acknowledgement, snooze, schedules and delivery
failures can still prevent recovery delivery. See
[reminders and recovery](CONFIGURATION.md#alert-reminders-and-recovery-notifications).

## Detect an outage of Pulse itself

Pulse needs its server and an outbound connection to send notifications.
Configure the **External watchdog** under **Alerts → Notifications** with an
independent Healthchecks-compatible service outside the power and network
failure you want to detect. External watchdog ping URLs are capped at
**2,048 characters** and must be absolute `http` or `https` base success URLs,
without embedded user credentials, URL fragments, or `/start`, `/fail`, or
`/log` path suffixes (Pulse appends `/fail` itself when signalling a stall). To keep the watchdog
independent of the Pulse host, Pulse rejects `localhost`, `*.localhost`,
loopback, unspecified, link-local, and its own local interface addresses both
when saving literal IPs and after DNS resolution at dial time, while still
allowing separately hosted LAN or private-network watchdogs. Pulse also
rejects cloud metadata, credential and platform service hosts and addresses
(such as `metadata.google.internal`, `169.254.169.254`, `168.63.129.16`, and
`100.100.100.200`), including IPv4 destinations embedded in NAT64, 6to4,
Teredo, or ISATAP IPv6 addresses. On hosted Pulse Cloud, organization
administrators are also held to the tenant outbound policy, so saving a
private-network or LAN watchdog ping URL returns HTTP `403` without changing
the saved configuration. Importing a configuration backup
(`POST /api/config/import`) with an excluded External watchdog ping URL is
refused the same way with HTTP `403` (`Backup not imported.`) before anything is
staged. Watchdog pings
bypass process-wide HTTP proxy environment settings and refuse HTTP redirects
so the secret ping URL path is not exposed to an environment proxy or forwarded
to another origin. Pulse stores the saved ping URL encrypted, omits it from
`GET /api/alerts/deadman/status`, and returns only a redacted placeholder
(`***REDACTED***`) with `configured: true` from `GET /api/alerts/deadman/config`
(re-submitting that placeholder in `PUT /api/alerts/deadman/config` keeps the
existing URL unchanged). The [watchdog setup and verification recipe](TROUBLESHOOTING.md#no-alert-when-pulse-power-or-internet-goes-down)
explains heartbeat timing and a controlled outage test.

For website, port and device reachability, use [availability checks](AVAILABILITY.md).
Pro remote probe agents report back to Pulse. They do not replace the independent
watchdog or deliver notifications while Pulse is down.

A successful watchdog heartbeat means the receiver heard from Pulse. Pulse
sends it based on recent activity in the monitoring loop. It sends `/fail`
instead when a poll has been running for longer than the poll time limit plus
two minutes and no other poll has returned since it started. A scheduled poll
deferred before execution to wait for a circuit-breaker retry deadline keeps its
protected retry slot without counting as a returned poll, so breaker deferrals
do not hide a polling stall from the watchdog or its standing stall alert. A
later admitted poll that runs and returns still counts. It also sends
`/fail` when an agent report has been processing for three minutes and no other
agent report has been applied within the last three minutes since it started,
which covers installs that only use agents. Unlike scheduled polling, agent
intake has no next scheduled run to wait for, so an older sibling completion
expires after three minutes and does not hide a still-wedged report
indefinitely (with no applies in flight, an idle agent intake is never
stalled). One stuck system or agent does not trigger `/fail` while
Pulse keeps polling the others or applying their reports, even if they are
polled only every few minutes. A heartbeat does not show that every poll
succeeded, every agent report was accepted or alert rules ran. A `200` from
`/api/health` only means the web server answered. On standalone servers,
`/api/health` can also report `websocketStateStalled: true` (which surfaces an
amber **Updates stalled** warning in the dashboard header), while its absence
still does not prove polls finished, agent reports were applied or alert rules
ran.

Pulse also withholds a healthy heartbeat and sends `/fail` when due scheduled
polls sit in the queue with no worker dequeue or return progress for the same
poll time limit plus two minutes, even when another worker still holds an older
claim. Reordering or backdating due queue entries does not reset that stall
timer. An empty or future-only queue resets it. Each watchdog HTTP attempt,
including retries after a transient delivery failure, re-checks monitoring
progress and evaluates freshness after the read so an expired sample cannot
renew a healthy heartbeat and fresh progress can recover the same cycle.
**Last ping attempt** records the most recent request, while **Last success**
advances only on an accepted healthy heartbeat. When Pulse detects a monitoring
stall, it raises a standing **Monitoring stalled** alert on
**Alerts → Overview** linking here (**Check monitoring progress**). That local
alert only shows that Pulse detected the stall. Check the external watchdog
separately, because the alert does not confirm the watchdog received Pulse's
`/fail` signal, and a hung or unreachable Pulse server cannot raise or update
the local alert.

An open dashboard also says in the page, under the header, when it stops
receiving live updates, including in kiosk mode where the header is hidden. A
server-reported stall shows at once. Otherwise, a new interruption gets 30
seconds to recover, so an ordinary reconnect does not flash a warning. Once
shown, the warning stays visible and updates as the reason changes. The notice
gives the time of the last refresh, so you can tell how old the readings on
screen are. It reports only this browser's view: it does
not tell you whether Pulse is still polling or sending alerts, and it cannot
alert you when nobody is looking, which is what the external watchdog is for.

If readings look frozen while the monitored systems still respond, check each
collection path separately, allowing for normal poll and report intervals and
retry delays:

- **Polled platforms:** Check the newest stored sample times in
  [History](METRICS_HISTORY.md#read-a-history-panel) and the live readings on
  each expected connection. **Latest from device** and **Latest recorded** can
  include points the device kept during a Pulse outage, so a new chart point
  alone does not prove Pulse polled again.
- **Agents:** Check **Last seen** (shown as **Seen** on narrow screens) and
  the readings you need in **Machines**. For Pulse Agent machines, **Last seen**
  does not tell you when readings were collected. After an outage, a recent time
  can reflect a queued report rather than fresh collection. Check **Docker**
  hosts separately: container reports use their own stream and can stall even
  while machine reports keep arriving from the same agent.
- **Platform alert tables:** Across Docker (**Active Alerts**), Kubernetes
  (**Active Alerts**), TrueNAS (**Health Alerts**), and VMware (**Health
  Signals**), rows whose provider or agent went quiet show an amber **Stale
  data** cue beneath the resource name while keeping their **Critical**,
  **Warning**, or **Info** severity indicator visible. When a Docker,
  Kubernetes, TrueNAS, or VMware source reports an explicit collection failure
  (`error`, `failed`, or `unauthorized`, plus Kubernetes `offline`,
  `unreachable`, or `disconnected`), affected **Active Alerts**, **Health
  Alerts**, and **Health Signals** rows instead show **Collection error** (or
  **Collection degraded** for a degraded Kubernetes source) with the live age
  derived from that provider's own `lastSeen` timestamp when valid rather than
  borrowing an unrelated impaired source's staleness age. The inline cue wraps
  cleanly on narrow screens, and alert-table search matches both `collection
  error` and `stale data`. Expanding the row displays a
  warning notice stating that the alert reflects the last report received and
  may no longer be current, along with the last collection error when recorded.
  The cue clears automatically once live reporting resumes. A stale alert entry
  does not prove the condition is still active or that it cleared, and
  acknowledging an alert does not restore collection.
- **Alert rule evaluation:** If a threshold alert is already open,
  [check whether it was reevaluated](#check-whether-an-open-threshold-alert-was-reevaluated)
  through `GET /api/alerts/active` without changing a rule or forcing an alert.
- **Prometheus scrapes (if already enabled):** Compare
  `pulse_monitor_poll_total` by `result`. Rising errors mean Pulse is still
  recording poll outcomes. If several expected sources give no new results,
  check whether collection has stopped.

[Check real alert delivery separately](#choose-where-notifications-go).

### Warn when expected polls stop succeeding

If you already scrape Pulse with Prometheus, set two alerts there rather than
in the Pulse instance you want to watch. Keep the alert evaluator and its
notification path outside the failure you want to detect. Use your existing
protected scrape path. Do not open the metrics port to set up these rules.

**Pulse metrics unavailable.** Alert when Prometheus cannot scrape the expected
Pulse target, has no scrape series for it, or is only seeing a stale `up`
sample:

```promql
group by (job, instance) (
  (up{job="pulse", instance="pulse-a.example:9091"} == 0)
  or (time() - timestamp(up{job="pulse", instance="pulse-a.example:9091"}) >= 90)
  or absent(up{job="pulse", instance="pulse-a.example:9091"})
)
```

Keep the grouping so a failed, stale or missing scrape has the same alert
labels. Without it, an extra label such as `environment` disappears with
the scrape series and can restart the alert's pending timer mid-outage.

**No recent successful poll.** Alert for a connection you expect to keep
polling. This checks Pulse's scrape-time age gauge for an overdue poll, a
recorded failure with no success yet (`-1`), or a missing series only while the
matching Pulse scrape is fresh and succeeding:

```promql
group by (job, instance, instance_type, exported_instance) (
  (
    pulse_monitor_poll_staleness_seconds{
      job="pulse", instance="pulse-a.example:9091",
      instance_type="pve", exported_instance="home-pve"
    } > 300
    or pulse_monitor_poll_staleness_seconds{
      job="pulse", instance="pulse-a.example:9091",
      instance_type="pve", exported_instance="home-pve"
    } == -1
    or absent(pulse_monitor_poll_staleness_seconds{
      job="pulse", instance="pulse-a.example:9091",
      instance_type="pve", exported_instance="home-pve"
    })
  )
  and on (job, instance)
    (up{job="pulse", instance="pulse-a.example:9091"} == 1)
  and on (job, instance)
    (time() - timestamp(up{job="pulse", instance="pulse-a.example:9091"}) < 90)
)
```

Replace the example labels and check that the age series appears during normal
polling before enabling the rule. Using `pulse_monitor_poll_staleness_seconds`
measures elapsed time on the Pulse server at scrape time, avoiding false alerts
or missed overdue polls when the Pulse and Prometheus clocks disagree. Older
Pulse builds that only updated the age gauge when a result was recorded need
`time() - pulse_monitor_poll_last_success_timestamp > 300` (plus `absent(...)`)
with aligned clocks instead. The grouping keeps the same alert labels across
missing, failed-before-first-success (`-1`), and overdue states so Prometheus
does not restart the pending timer mid-outage. Both rules return 1 for an
alerting label set, not the age of the sample or poll.

The 90-second sample age limit is an
example for a 30-second scrape interval; adjust it to your scrape interval and
allow for normal scrape delays. Without that fresh-scrape check, a scrape gap
lets Prometheus reuse a cached sample until lookback expires, keeping an old
poll-stall alert firing (or hiding a new stall) and then clearing silently. If
the poll alert disappears during a scrape gap, that does not mean polling
recovered. With
Prometheus's default label handling (`honor_labels: false`), `instance` is the
Pulse scrape target and `exported_instance` is the connection name reported by
Pulse. If you keep exporter labels or relabel metrics, use the actual labels
and match on the labels that identify the scrape target. For PBS, use
`instance_type="pbs"` and its own connection name. Because these series have no
workspace label, if two workspaces on the same Pulse server share a connection
type and name, a fresh poll in one can keep this alert quiet for both.

The 300 seconds is an example, not a Pulse default. Allow for the connection's
normal poll interval, poll duration and retry delays. Give each alert a
Prometheus `for` duration. For the poll alert, make it long enough to allow the
first success after a normal restart. Update or pause the rule if you remove
or intentionally pause the target.

A poll warning means Pulse has not recorded a fresh success for that
connection. An increasing `pulse_monitor_poll_total` series with
`result="error"` means polls are still returning failures. Each scrape emits
`pulse_monitor_poll_last_success_timestamp` and
`pulse_monitor_poll_staleness_seconds` from one snapshot of the latest
successful completion, so a delayed older result still counts in
`pulse_monitor_poll_total` without moving that completion backwards.

**For PBS, treat this as a contact alert.** On builds that report partial
polls, the age can drop and the warning can clear when PBS answers but a
reading fails. Check `pulse_monitor_poll_total` for the same connection with
`result="partial"`. If that series first appears at `1`, check the raw samples:
a graph of `increase()` can miss the first recorded result. No partial series
does not prove a clean poll. Confirm that the affected reading advanced. If
backup history stopped, check for the expected snapshot in **Proxmox → Backups**
as well. That history is collected separately from the connection poll.

If scrapes keep succeeding with no new poll outcomes, check the scheduler and
agent series already on that scrape target (an absent series on an older build
is not zero):

- **Backoff still active:** `pulse_scheduler_breaker_retry_seconds` for the
  same connection shows time left until the recorded retry deadline. Zero
  means the deadline has passed or none was recorded, not that a poll ran.
- **Poll waiting in queue or on a worker:** compare
  `pulse_scheduler_queued_poll_overdue_seconds` and
  `pulse_scheduler_claimed_poll_overdue_seconds` (`stage="waiting_for_slot"`
  and `stage="running"`) across fresh scrapes. Growing ages show queued or
  claimed polls falling behind their schedule or timeout budget. A worker stays
  visible under `stage="running"` even while occupied in panic recovery logging
  after releasing its queue claim. Under `POLL_TASK_WORKERS`, a confirmed
  removal releases a claim still waiting under `stage="waiting_for_slot"`
  without starting provider setup or changing the worker limit so another due
  target can run, preserving any explicit replacement's due time while
  already-admitted `stage="running"` polls keep their claim until they return.
  Both default per-monitor workers and the process dispatcher also check claim
  retirement again at the execution boundary before provider setup, so a target
  removed or replaced after dequeue or slot admission skips starting an
  obsolete poll while keeping any saved replacement's own due time. When an
  already-admitted `stage="running"` poll returns after its monitor context or
  queue claim was retired, the worker releases the slot without reading
  provider cadence to plan a successor while still preserving any explicit
  replacement schedule.
  A stopped scheduler drops out of
  `pulse_scheduler_queued_poll_overdue_seconds` even if a blocked worker has
  not returned yet, so keep checking
  `pulse_scheduler_claimed_poll_overdue_seconds` for that worker. Zero does not
  prove polling recovered. On builds that skip busy queues during a scrape,
  a missing queued-overdue sample does not mean the queue is empty. Check the
  next fresh scrape, and use dispatch idle and claimed-poll ages in the meantime.
- **Due polls no longer being taken:** on builds that expose it, compare
  `pulse_scheduler_due_poll_dispatch_idle_seconds` across fresh scrapes. The
  queued overdue age shows how late the oldest queued poll is. This gauge shows
  how long a running scheduler has had due polls without taking one or getting
  a claim back. A backlog can be five minutes late while a worker took a poll a
  second ago, and then this gauge reads low. A value that keeps rising means
  dispatch has stopped, even if another scheduler is busy or a worker still
  holds a claim. A zero can mean there is no due work, or that work just
  became due, was taken, or had a claim returned. A stopped scheduler drops
  out of the gauge. Check poll results and the affected reading before
  calling it recovered. A missing series on an older build is not zero.
  This gauge has no connection or workspace labels. The Prometheus metrics guide
  (`docs/monitoring/PROMETHEUS_METRICS.md`) has a copyable alert set at 240
  seconds, where Pulse's own external watchdog treats dispatch as stopped with
  default settings.
- **Unfinished poll planning:** if both overdue gauges stay at zero while
  expected poll counters stop moving, check
  `pulse_scheduler_poll_planning_age_seconds` across fresh scrapes. A rising
  age means an active poll planning pass has not finished reading provider
  rosters, building the plan, or queuing tasks before any work reaches the
  queue. When a monitor is retired during a planning pass, Pulse abandons the
  returned plan once cancellation is observed instead of queuing tasks or
  running post-plan statistics and alert reconciliation, while keeping any
  still-running roster read visible in
  `pulse_scheduler_poll_planning_age_seconds` until it returns. Availability
  check planning runs in its own single-slot detached pass, so a blocked
  Availability catalog read or synchronous panic recovery log write also keeps
  `pulse_scheduler_poll_planning_age_seconds` rising until that pass returns
  and releases its slot, even while ordinary provider poll cycles continue
  advancing. Use `pulse_scheduler_poll_phase_age_seconds` and
  `pulse_scheduler_poll_phase_active` (`phase="planning"`, `"post_plan"`,
  `"availability_planning"`) on current builds to separate occupied ordinary
  poll cycle slots from a detached Availability plan. Zero means no
  active planning wait is measured at scrape time, not that polling recovered
  or that alert rules ran.
- **Unfinished post-planning work:** also check
  `pulse_scheduler_poll_post_plan_age_seconds` across fresh scrapes. A rising
  age means a cycle is still holding a slot after planning returned (counting
  WebSocket clients, updating poll statistics, or synchronizing alert state).
  It can rise at the same time as `pulse_scheduler_poll_planning_age_seconds`
  because each gauge tracks the oldest cycle in its own phase. Cancellation
  does not clear it until the cycle returns, and zero means no measurable
  post-planning wait at scrape time, not that polling recovered or that alert
  rules ran.
- **Parked poll failures:** `pulse_scheduler_dead_letter_depth` counts terminal
  poll entries still parked in running schedulers at scrape time by
  `instance_type` and `instance`. After a connection recovers, or its scheduler
  stops or is replaced, a label with no remaining entries reads `0` for up
  to five minutes after its last positive scrape, then the series disappears.
  Neither zero nor an absent series proves polling is running. Compare with
  `pulse_monitor_poll_total` and `pulse_monitor_poll_last_success_timestamp`
  in the same window.
- **Unfinished PBS backup-history scans:** compare
  `pulse_monitor_pbs_backup_scan_active` and
  `pulse_monitor_pbs_backup_scan_age_seconds` across fresh scrapes. Foreground
  PBS datastore polls can keep succeeding while a background backup-history
  scan stays stuck past its five-minute timeout. Both gauges are server-wide
  without instance labels, so zero or an absent series does not prove snapshot
  collection completed for a datastore. Verify the datastore's backup history
  directly.
- **Agent reports:** inspect `pulse_http_requests_total` with `method="POST"`
  separately for `/api/agents/agent/report` (or legacy
  `/api/agents/host/report`), `/api/agents/docker/report`, and
  `/api/agents/kubernetes/report`, split by `status`. Do not add the routes
  together: machine reports can keep succeeding while Docker or Kubernetes
  reports stop. Also graph `pulse_monitor_agent_report_apply_age_seconds`
  across fresh scrapes: HTTP request counters only advance when a request
  returns, whereas this process-wide gauge measures how long the oldest
  in-flight Host, Docker (including Podman), or Kubernetes report apply has
  been running or waiting. A rising age shows at least one report apply is
  still unfinished even if other requests keep completing. The gauge has no
  labels, spans all workspaces, excludes Proxmox registration checks, and
  returning to zero does not prove that an apply succeeded or that stopped
  requests reached the apply step. Verify recovery from the affected agent's
  own readings.

Use the [missing-data checks](FAQ.md#no-data-showing) to narrow it down
without restarting Pulse or sending test traffic. Neither alert above checks
whether Pulse evaluated its alert rules.

### Check whether an open threshold alert was reevaluated

An open alert can be evaluated again without firing a new notification or
clearing. Active alert counts and notification history do not prove each
evaluation ran.

For a threshold alert that is already open, read
[Active alerts](API.md#active-alerts) (`GET /api/alerts/active`) in your
signed-in Pulse browser, or with a `monitoring:read` token from a private
header file. Take two readings on the same Pulse server and workspace,
separated by the normal poll or agent report interval for that rule.

1. Match the same alert occurrence by both `id` and `startTime`, because a
   later firing of the same rule can reuse `id`.
2. Compare `metricStatus.observedAt` between the two readings. When it moves
   forward, Pulse evaluated that threshold again even if the value stayed
   inside the hysteresis band (`metricStatus.phase` set to `breaching`,
   `latched`, or `recovering`).
3. Keep `lastSeen` and `metricStatus.lastBreachAt` separate from `observedAt`:
   they date the latest reading that met the trigger, not a newer latched or
   recovery check.

`metricStatus` is live in-memory state and is omitted from durable checkpoints,
so it is absent immediately after a Pulse restart until the next evaluation.
Active-alert recovery checkpoints and degraded recovery markers are capped at
16 MiB. If active alerts exceed that limit, Pulse leaves the largest records
out of the checkpoint file and marks degraded markers incomplete so startup
restores from the SQLite alert projection and journal tail without deleting
omitted active alerts. Non-threshold alerts and older builds can also omit
`metricStatus`. A missing field, missing alert, unchanged timestamp, or failed
request does not establish progress or prove a stall on its own. Checking one
open rule does not prove other rules ran or that any destination accepted a
notification. Keep the full response private, and do not lower thresholds or
force a test alert just to run this check.
