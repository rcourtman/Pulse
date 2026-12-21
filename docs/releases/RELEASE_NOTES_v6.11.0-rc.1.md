# Pulse v6.11.0-rc.1 Release Notes

This release candidate opens the `v6.11.0` candidate line after stable `v6.10.0`, which remains the rollback target.

Pulse makes it easier to see when monitoring has fallen behind and what was last reported. You can trace where workloads run, inspect standalone guests, and see why an alert or Docker update needs attention. Pulse also detects more problems that can leave the dashboard stuck.

## Highlights

- Map now shows hosts, workloads and their connections on stable installs.
- Machines → VMs now lists Libvirt/KVM and XCP-ng guests reported by standalone agents on stable installs.
- Plans & Billing now offers Pulse Business with unlimited seats, custom app and PDF branding, and next-business-day support.

## What's improved

- **Old readings show how long they’ve been stale.** Ages update in tables, drawers and banners while the page is open. Banners put sources that have never reported first, followed by those silent the longest.
- **Map distinguishes old readings from current faults.** Its banner says whether collection has stalled across the estate or just in the current view. Stale tiles lose their green status, and drawers let you filter to resources that stopped reporting.
- **Map puts Docker workloads inside the Proxmox guests that run them.** A guest and its matching single app can share a tile with ports and routes intact. Unhealthy or stopped apps keep their own tiles.
- **Map stays readable on busy installs.** Short hosts stack, connections share a line and short windows can scroll. Compact mode names up to eight checks. The traffic summary names the busiest resource, and live refreshes preserve hover and click targets.
- **Machines flags stale VM shutdowns.** A VM last seen shut down moves to Attention when readings go stale. Drawers label old metrics and temperatures, and a stalled Docker or Availability source leaves fresh agent readings intact.
- **Workloads can colour I/O by throughput.** Choose View → I/O values → By rate to colour each network and disk reading by its speed. Outliers remains available.
- **Workloads can show QEMU guest-agent versions.** Enable QEMU agent under View → Table on wide layouts. You can sort and search the versions Pulse already has.
- **The dashboard says when live updates stop.** It shows the last update time. During a long connection wait, Pulse checks whether the server answers and reports a known dashboard stall. Troubleshooting is available before the workspace loads.
- **Action Review leads with the recorded outcome.** It distinguishes confirmed and uncertain results, and checks for pending agent replies after a dropped connection without repeating the action. Actions shows loading status and updates ages live.
- **Alert Thresholds bulk edits stick.** Staged changes for Proxmox VMs, LXCs and Docker containers survive refreshes. The editor offers supported metrics, counts staged changes and blocks invalid values.
- **Threshold cards restore per-metric controls.** Select resources in bulk, set delays, reset factory defaults and see Custom badges and saved notes. Notes survive later edits, and Container Runtimes restores the global Offline toggle.
- **Machines makes agent actions easier to reach.** The drawer offers View VMs and two-step removal. Read-only users see no removal controls, and re-enrolled hosts reappear after removal.

## Alerts and notifications

- **Thresholds explains which intent policies apply.** It summarises active rules, retries failed loads and explains previews, including backup context and unsaved changes. Removing an override asks for confirmation.
- **Alerts Overview keeps incident evidence in view.** Refresh timelines without losing loaded details, open earlier events and see the last threshold breach inline. Select all or none of the filters, reset empty results and see the active resource policy.
- **Snooze shows which alert will pause and when.** Expiry appears in local time. Resume changes back to Snooze when the period ends.
- **Alert History updates ongoing durations live.** The Frequency chart shows counts and severity for the selected period and works with a keyboard. Empty filters offer a reset, and clearing history asks for inline confirmation.
- **Delivery Activity explains what happened.** Filter by outcome, expand batches and see why deliveries were held or deferred, how often they retried and which failure was most common over the selected period.
- **Delivery recovery and rehearsal show their progress.** Retained deliveries ask for confirmation before retry or dismissal. Rehearsal shows readable results. For TLS errors, fix certificate trust or the hostname before retrying.
- **Alert Schedule spells out timing.** It names quiet weekdays, labels zero-minute grouping as immediate and shows escalation delays and critical repeats. Empty levels and disabled destinations are flagged.
- **Manual SMTP defaults to STARTTLS on port 587.** Notifications flags mismatched settings for ports 587 and 465 and offers a one-click fix. Test controls explain when email is off.
- **Webhook and Apprise forms flag setup gaps.** Webhooks confirm deletion and flag missing fields or templates that failed to load. Apprise points out missing targets or server URLs. Both explain when tests are unavailable.
- **Local webhooks work with dual-stack localhost.** Allowlist 127.0.0.1 for an IPv4 receiver even when DNS also returns ::1. Allowlist ::1 for an IPv6-only receiver.
- **Telegram accepts public channel and supergroup usernames.** Enter an @username or a numeric chat ID. Webhooks Help covers message escaping, long-message splitting and custom template limits.
- **Alert processing does less work on large installs.** Publishing alerts takes less work, empty override lists skip inventory scans and recovery saves omit changing metric details. Slow logs hold up fewer checks.

## Disks and storage

- **Storage names stale pool and disk sources.** Pools and Physical Disks respect the current filters and keep last-known SMART data, temperatures and faults in view. Pool details flag stale member disks under Worth checking, even when the pool is current.
- **Long node names fit in the Storage Pools filter.** The dropdown and selected value wrap while keeping the clear button visible.
- **Matching sensor labels stay separate in Machines.** Update Pulse and the host agent to track each NVMe drive, memory module or fan controller by chip address. Older history may still contain mixed samples.
- **Large NVMe counters preserve SMART readings.** The updated host agent keeps health, temperature, wear and media-error warnings. Disk details label capped counters At or above reporting limit.

## Proxmox, PBS and backups

- **Proxmox Overview names clusters and nodes with stale readings.** Failed collection leaves the last known node and guest values visible. Fresh VE readings stay current if only a linked agent falls behind.
- **Mail Gateway shows service faults and old readings.** The table and drawer keep last-known uptime, mail and queue values, and search finds agent and identity hostnames again. Spam scores use the correct warning colours and show counts above each bar.
- **Ceph clarifies health and monitor counts.** Filter for Unknown or search for stale data. The Monitors column shows reported or running counts and makes clear when quorum is unconfirmed.
- **Backup Servers keeps readable PBS details during failures.** Capacity, deduplication, fill forecasts and job results stay visible with the error. Retained jobs say Last report, unread datastores say Unavailable and unhealthy servers lose green status.
- **Replication keeps jobs and open details after a failed refresh.** The banner names affected nodes. Old schedules show the last reported time with completion unconfirmed. Current schedules say how late the job is.
- **Backup Coverage explains gaps.** Unprotected workloads show reasons such as Only guest snapshots. Stale totals say Protected at last read and keep known exceptions visible.
- **Backup Jobs distinguishes empty from incomplete history.** A complete read with zero jobs says No jobs recorded. An incomplete read with no results says No outcomes observed.
- **Backup colours follow each guest’s settings.** Workloads and guest details use the guest’s own Fresh Hours and Stale Hours where set.
- **Backup settings changes get a catch-up scan.** Saving while a Proxmox or PBS scan is active leaves the next scan due. PBS discovery and Proxmox archive scans hold up less unrelated monitoring.
- **Proxmox and PBS polls use less temporary memory.** VE reuses storage and guest network data. PBS decodes node status once and closes each datastore response before fetching the next.
- **Proxmox peer temperatures can use either existing root SSH key.** The host agent tries both when present and logs failures. Optional SSH reads stay within the poll budget, up to 10 seconds.
- **PBS edits preserve disabled collectors.** Debug logs explain skipped scans. To enable backup collection on an existing connection, use the API steps in PBS Help to keep the saved token secret.

## TrueNAS, vSphere and Docker

- **TrueNAS names stale systems and keeps the last readings.** Overview shows when systems last reported or counts affected alerts. Storage, Protection and details keep known faults visible. A linked agent can still supply fresh host readings.
- **TrueNAS CORE counts each whole disk once.** Live Disk I/O and History skip partition entries when the parent disk is listed. If a total is unavailable, the drawer explains missing or mismatched samples and names missing devices where possible.
- **TrueNAS Protection clears finished replication tasks from Running.** When Pulse records a completed, failed or warning result, the old Running row disappears and the task history stays available.
- **vSphere Health distinguishes missing alarms from an empty list.** Overview stays available if alarms fail to load. Retry Health in place and see the last readable alarms with stale or degraded status.
- **vSphere names affected vCenters.** Hosts show last-reported power and collection errors. Datastores, Networks and Activity name stale sources. Networks counts attached VMs separately even when they share a name.
- **Docker names hosts with old readings.** Banners cover Applications, Images, Networks, unified Storage and Swarm managers. Host details retain known faults and label unreported network rates as unavailable.
- **Docker Applications shows confirmed health.** Compose shows Running when every container reports running and Healthy when checks confirm it. Old or uncertain service checks lose green status and retain the last latency and known failures.
- **Docker Containers shows active alerts alongside health.** Rows show the highest severity and alert type. Use Active alerts to see affected containers.
- **Docker checks in-place updates before pulling or stopping containers.** Auto-remove, anonymous volumes and shared container networking can block an update. Pulse also stops early if it cannot check dependencies.
- **Failed Docker updates show whether the original was restored.** Logs explain failures, and Pulse keeps the original until the new container is healthy. Recreates use new image defaults, keep explicit settings and can use saved registry credentials.
- **Docker update badges show the actual check age.** Cached results keep their original time. Pinned and locally built images have neutral labels, and status details can be opened from the badge.
- **Docker deployment and logs show failures inline.** Applications shows post-deploy observations, recent activity ages, retry guidance and live log status. Host Manage shows why an update command failed and when a check is busy.

## Install, updates and agents

- **The v6 installer recognises v5 servers.** For a manual systemd or Proxmox LXC upgrade, use the installer from the v6 release you’re installing. The old v5 `/bin/update` helper ignores version pins.
- **Older agents can upgrade without hanging on the installed binary.** Use the agent installer served by this release to keep the saved token and ID. The v6 Upgrade Guide lists affected older versions and recovery steps.
- **Update checks can be retried from the banner.** The banner shows when instructions or readiness checks failed. Pulse Pro Docker commands can be copied after a refresh and work with images pinned by digest.
- **Pulse Pro Docker steps persist your chosen image.** Switch and update instructions put registry sign-in before the pull and show how to save the pinned image in the Compose project’s `.env` file for future runs.
- **Update dialogs keep key controls in reach.** Start Update stays visible while warnings scroll. A stall shows the last step, percentage and live elapsed time. Failures keep View History and Reload Page available.
- **The updater warns about low-memory installs before starting.** The in-app dialog points small hosts and LXCs to manual update steps. Logs explain when a temporary backup disappears and record the previous version.
- **Host agents send metrics sooner when package checks are slow.** Package checks and cleanup run in the background. Package status stays unknown until a result arrives, and agent logs identify slow stages of the first report.
- **Agent health lists registered modules only.** Status messages for unknown modules stay out of the health report.
- **Auto-Update Help explains which updater runs.** It covers Community timers, the built-in Pro updater, explicit Preview opt-in, unsupported installs and the host switch for disabling unattended updates.

## Pulse Pro, AI and hosted

- **Community Settings shows locked previews of paid controls.** Find Data & Reports, Roles, Users, Audit Log, Audit Webhooks and Agent Profiles where relevant.
- **Pro shows and enforces its three named seats.** Settings → Security → Users shows usage. At the limit, admins can still edit seated users’ roles or clear roles to free a seat. Lifetime and grandfathered plans keep unlimited seats.
- **Paid features point to Switch to Pulse Pro.** Licensed Community users can open Plans & Billing from Patrol or Audit to switch or get Docker commands or a download. Preview installs can switch to their matching Pro build on default settings.
- **Admins see failed payments and pre-v6 renewal steps.** Plans & Billing shows where to update payment details and the grace deadline when known. Plans Help covers the 14-day grace period and Manual key recovery for older plans.
- **Cloud Companion is available in Preview builds.** Pro and Business users can set up off-site outage and recovery webhooks or opt into remote browser access with revocable links and their usual Pulse login under Settings → System → Cloud Companion.
- **Hosted MSP signup supports more plans.** Configured Solo, Starter, Growth and Scale tiers offer self-serve checkout with 14-day trials by default. Operators can see workspace usage and enable network isolation for hosted tenants.
- **Hosted Pulse can monitor Proxmox VE and PBS without a VPN.** If direct polling fails during auto-registration, Pulse can read the API over the agent’s outbound connection. Webhook templates send alert and recovery events to HaloPSA and ConnectWise.
- **Patrol setup works with scheduled scans off.** Configure a provider and check model readiness before turning scans on. Alert-backed findings stay in the Inbox. Help explains Ask first, which requires approval before a proposed fix runs.
- **Patrol shows what it checked.** The Inbox explains disabled, pending and failed runs and stale coverage. History corrects healthy labels on empty runs, and Patrol shows nearly full mounts, usage, thresholds and backup status.
- **Patrol keeps run and investigation controls current.** Run ages, approval expiry and the Re-investigate timer tick live. Retry failed loads or show active findings from an empty filter, and confirm objective deletion inline.
- **Patrol narrows checks and tracks AI spend.** Tools follow configured integrations, scoped runs probe selected guests and investigations keep 200 messages. Budgets count interrupted Anthropic streams and retries once and use cache rates when available.
- **Custom OpenAI-compatible providers can list their own models.** Pulse accepts unfamiliar model IDs, valid buffered replies and reported context limits. Discovery uses the standard model list without custom gateway headers.

## Monitoring and service health

- **Availability Table and Fleet show why checks need attention.** Rows flag stale results, unknown freshness and checks that could not be matched to a resource. The last latency or failure stays visible alongside the number of reporting locations.
- **Availability history stays with the selected check and workspace.** Failed history loads offer Retry. Switching checks clears the old timeline, and the response-time chart supports keyboard inspection with live point details.
- **Kubernetes shows stale or degraded clusters across tabs.** Tables, drawers and search show collection errors, and totals separate confirmed healthy nodes, pods and deployments from attention and unknown states. Overview shows the active cluster scope.
- **Kubernetes explains node and quota gaps.** Nodes show readiness reasons and active alerts. ResourceQuota distinguishes missing usage or limits from a measured zero.
- **Monitoring resumes sooner after a config reload.** Polling resumes as soon as the reload finishes. Cancelled workers leave unstarted polls due, and removed targets free waiting slots without being contacted.
- **Slow work holds up fewer monitoring paths.** Availability planning and saves hold up less Proxmox and alert work. Inventory reads and slow logging block fewer TrueNAS and vSphere results, agent reports, Docker commands and dashboard updates.
- **The external watchdog detects stalled polls and agent reports.** It flags polling when all active polls stop progressing or both regular cycles stay blocked. It flags agent intake after three minutes with a stuck report and no completed reports.
- **Watchdog status keeps the last confirmed heartbeat.** Incomplete refreshes preserve overdue warnings. Interruption times appear in UTC. Signals continue during checkpoint writes, and a failed write raises a local alert.
- **Prometheus shows where collection is stuck.** Gauges track planning, later work, overdue polls, agent reports, connection alerts and delivery checks. Results show partial PBS and Mail Gateway polls, failed TrueNAS or vSphere polls and timeouts.
- **Monitoring Help explains how to verify recovery.** Prometheus examples check for fresh scrapes. Scheduler Health and Recovery Help explain how to compare current poll results, fresh agent readings and alert evaluations in the affected workspace.
- **Stalled metrics writes show up in Diagnostics and alerts.** SQLite writes have time limits. Pulse flags stalls in-app and through the external watchdog, and exits with a log message if the database driver crashes.
- **Availability storage recovers from failed writes.** A failed batch leaves no partial history, temporary locks retry and lookups use less work. On shutdown, Pulse cancels stalled writes and closes live dashboard connections before monitoring stops.

## Security

- **The security banner reflects checks Pulse can verify.** It recognises HTTPS through trusted reverse proxies, explains when authentication is off and lists the checks behind the score. Dismissal periods work with a keyboard.
- **Agent credentials stay with the authorised host and workspace.** Enrollment, host binding and command-runner rotation recheck access. Ambiguous, replaced or revoked credentials cannot read probe secrets or self-uninstall an agent.
- **Proxmox auto-registration preserves concurrent edits.** Saving rechecks token access, endpoint and TLS settings. Failed attempts leave the saved connection intact, and simultaneous PBS registrations avoid duplicates.
- **Credential changes survive reloads and interrupted restores.** Login changes preserve other settings. Superseded tokens stay blocked while a restored token list loads.
- **Unsafe settings files are rejected.** Pulse preserves saved configuration if a write is too large and rejects files that could hang reads or backups with conflicting system settings.
- **Assistant and Patrol respect workspace boundaries.** Requests stop if Pulse cannot resolve the requested workspace.
- **Telemetry opt-out stops pending failure reports.** The choice holds across imports and reloads. Opting back in excludes activity from the opted-out period.
- **Telemetry preview leaves saved state alone.** Settings → System → General counts loaded workspaces without creating an install ID. Opted-in reporting counts days of Map topology use through the API, CLI and MCP without sending the topology.
- **Rendered Markdown and chat use an updated HTML sanitizer.** The DOMPurify update addresses security advisories.
- **Update errors keep private download credentials out of view.** The browser, update history and logs show the artifact address with temporary access credentials removed.
- **SSO Help explains same-host connection failures.** If an identity provider is reachable only by loopback or link-local address, use local login until it has a reachable LAN or container-network address and final HTTPS URL.
- **Agent Security Help documents host-local opt-outs.** You can disable Proxmox peer SSH temperature reads or Docker registry credential access on the affected agent host.

## Other improvements

- **Empty filtered views offer a way back.** Reset filters in Workloads, Machines, VMs, Availability, Kubernetes, Storage, Proxmox, TrueNAS, vSphere, Docker and Alert Thresholds. Backups by date can show all days after an empty result.
- **More controls work with a keyboard or screen reader.** Platform headings stay available in empty and error states. Shared refresh controls, access settings, agent menus and Patrol disclosures have clearer labels, focus and contrast.
- **Dashboard refreshes do less work on busy installs.** Pulse patches changed rows. System Logs keeps routine connection events brief and includes useful origin details for rejected browser connections.
- **Read-only history leaves the database untouched.** Pulse can query existing SQLite history, including older formats, before the first write.
- **Optional Proxmox guest memory reads back off.** If a read may still be running and no earlier sample exists, Pulse waits five minutes before trying again so other guest reads spend less time paused.
- **API Help covers more operational tasks.** It documents resource storage, timelines and filters, backup reads, agent enrollment and charts, Actions, Docker log streaming, alert policies, destinations and update settings.
- **Issue forms use evidence you already have.** For missing LXC filesystems, include the agent profile and helper status if known. You can report a stalled upgrade without retrying. General prerelease feedback goes to Discussions.

## Known issues

- **Guest freezes and unexpected Windows guest restarts remain unresolved.** If you stopped monitoring after either happened, leave it stopped. Do not restart monitoring solely to test this release or this beta.
- **Stop Pulse before freeze-enabled backups and confirm polling has stopped.** Monitoring and alerts pause. Even after an OK backup, independently confirm thaw, fresh writes on every backed-up filesystem and normal workload operation before resuming.
- **Resume only services and timers that were active before the backup.** Avoid hooks that ignore failed stops or failed or unanswered thaw checks. On Kubernetes, preserve Pulse’s persistent storage and prevent replacement pods during the pause.
- **Guests can freeze without a VM lock.** Replication, cloning a running VM and importing disks can freeze guests. A read already in progress can interfere with thaw. Avoid manual guest-agent probes during backup, freeze or thaw.
- **Some Windows guests still lack Proxmox disk readings.** Use working Machines readings or check inside Windows. Keep existing agents and avoid guest restarts or forced probes solely to recover a reading.
- **Elevated memory use and out-of-memory stops are still reported.** Stage upgrades if memory pressure rises or readings stop. Compare LXC memory and swap at similar uptime, workload and limits. Keep samples separate across restarts or counter resets.
- **Use existing logs after memory stops or host lockups.** Keep Proxmox host kernel and Pulse logs private. Leave affected agents or Patrol disabled if paused. Avoid restarts, heap dumps or GPU load changes solely to reproduce the problem.
- **LXC updates can still stall during extraction.** Save the last updater output and check disk space and whether `/tmp` is RAM-backed. If you need a manual update, back up and stop Pulse first. Avoid retrying solely to reproduce the stall.
- **Windows agent updates can fail with Access is denied on a `.tmp` file.** If you need to update, use Agent Doctor with a Pulse HTTPS address Windows trusts. Keep endpoint protection enabled and preserve enrollment.
- **Agent updates can leave the privileged helper behind.** Use installer maintenance if you need a helper fix. If an older ARMv6 agent offers ARMv7, update manually for ARMv6 and keep its ID and enrollment.
- **TrueNAS CORE can still have missing readings.** If capacity or whole-host I/O is unavailable in Pulse, check TrueNAS Storage or Reporting with the existing connection. Keep the current API key and permissions.
- **The dashboard can stall while the server still answers.** Use Troubleshooting to verify polls, agent readings and alerts separately before relying on the dashboard again.

## Before you upgrade

- Windows Unified Agent binaries are not Authenticode-signed while SignPath remains unavailable and may show an Unknown Publisher warning. Verify downloads with the published checksums and detached signatures.
- Pulse Mobile is being retired on 31 March 2027. It keeps working until then. For alerts on your phone afterwards, add an ntfy, Gotify, or Pushover destination, and open Pulse in your phone's browser. Relay is no longer sold, and existing Relay subscribers now have Pro features at their current price. This candidate does not require a companion mobile release.
- The rollback target is stable `v6.10.0`. On systemd and Proxmox LXC installs, use this command only when `/bin/update` was installed by the Pulse server installer: `sudo /bin/update --version v6.10.0` to return to the previous stable release. For Docker Compose, pin `rcourtman/pulse:6.10.0` and recreate the container.
