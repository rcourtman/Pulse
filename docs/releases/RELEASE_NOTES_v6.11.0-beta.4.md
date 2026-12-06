# Pulse v6.11.0-beta.4 Release Notes

This beta follows `v6.11.0-beta.3` on the way to stable `v6.11.0`. Stable `v6.10.0` remains the rollback target.

Pulse brings Map and standalone VM monitoring to stable installs. Across the dashboard, you can see which readings are old and keep the last known values in view. Alerts are easier to investigate, and Docker updates show what happened when a replacement fails.

## Highlights

- Map now shows hosts, workloads and their connections on stable installs.
- Machines → VMs now shows Libvirt/KVM and XCP-ng guests reported by standalone agents on stable installs.
- Plans & Billing now offers Pulse Business with unlimited team seats, custom app and PDF branding, and next-business-day support.

## What's improved

- **Old readings stay visible with live ages.** Across platform tables, detail drawers and banners, ages update while the page is open. Banners name sources that never reported first, then those silent the longest. Known faults stay visible.
- **Map distinguishes stale data from current faults.** The banner shows whether collection is stale across the estate or just in the current view. Affected tiles lose their green status and keep known faults visible.
- **Map places Docker workloads inside the right Proxmox guest.** A guest and its matching single app can share a tile with ports and routes intact. Unhealthy or stopped apps keep their own tiles.
- **Map is easier to navigate on busy installs.** Short host cards stack, connections use a shared line, and short windows can scroll. Compact mode names up to eight checks, and live refreshes preserve hover and click targets.
- **Machines flags stale shutdowns.** VMs last seen shut down move to Attention when their readings go stale. Drawers label old metrics and temperatures, and a stalled Docker or Availability source leaves fresh agent data intact.
- **Workloads can colour I/O by throughput.** Choose View → I/O values → By rate to colour network and disk readings by their own speed. Outliers remains available.
- **Workloads can show QEMU guest-agent versions.** Enable QEMU agent under View → Table on wide layouts. You can sort and search versions Pulse already has.
- **The dashboard says when live updates stop.** The page shows the last update time. Connecting to Pulse checks whether the server is answering or preparing dashboard data has stalled, and offers Troubleshooting before the workspace loads.
- **Action Review leads with the recorded outcome.** It distinguishes confirmed and uncertain results and checks for pending agent replies after a dropped connection without running the action again. Actions shows when lists are loading and updates ages live.
- **Alert Thresholds bulk edits stick.** Edits apply to Proxmox VMs, LXCs and Docker containers, survive refreshes while staged, and offer only metrics each resource supports. The dialog counts staged changes and blocks invalid values.
- **Threshold cards have their controls back.** Select resources in bulk, set per-metric delays, reset factory defaults and see saved notes and Custom badges. Container Runtimes restores the global Offline toggle. Saved notes survive later edits.

## Alerts and notifications

- **Alert intent policies are easier to inspect.** Thresholds summarises active rules, retries failed loads and explains preview results, including backup context and unsaved changes. Removing an override asks for confirmation.
- **Alerts Overview makes incident evidence easier to reach.** Refresh a timeline without losing loaded details, select all or no filters, open earlier events and see the last threshold breach inline. The resource policy picker highlights the active policy.
- **Snooze controls stay current.** The dialog names the affected alert and shows expiry in local time. Resume changes back to Snooze when the period ends.
- **Alert History updates ongoing durations live.** The Frequency chart supports keyboard and touch, shows counts and severity for the selected period, and offers a quick way out of empty filters. Clearing history requires inline confirmation.
- **Delivery activity explains what happened.** Filter by outcome, expand batches with keyboard or touch, and see why deliveries were held or deferred, how many times they retried, and the most common failure during the selected period.
- **Delivery recovery and rehearsal are easier to follow.** Retained deliveries ask for confirmation before retry or dismissal. Rehearsal shows progress and readable results. For a TLS failure, fix certificate trust or the hostname before retrying.
- **Alert Schedule spells out timing.** Quiet days use weekday names, zero-minute grouping shows as immediate, and the summary includes escalation delays and critical repeats. Empty levels and disabled destinations are flagged.
- **Manual SMTP defaults to STARTTLS on port 587.** Notifications flags mismatched settings for ports 587 and 465 and offers a one-click fix. Test controls explain when Email is off.
- **Webhook and Apprise forms flag setup gaps.** Webhooks confirm deletion, show required fields and warn if templates fail to load. Apprise points out missing targets or server URLs. Both explain when tests are unavailable.
- **Local webhooks work with dual-stack localhost.** Allowlist `127.0.0.1` for an IPv4 receiver even if DNS also returns `::1`. For an IPv6-only receiver, allowlist `::1`.
- **Telegram accepts public channel and supergroup usernames.** Enter an `@username` or a numeric chat ID. Webhooks Help explains message escaping, long-message splitting and custom template limits.
- **Alert processing does less work on large installs.** Active lists and recent resolutions take less work to publish, empty override lists skip inventory scans, and slow logs are less likely to hold up alert checks or history.

## Disks and storage

- **Storage names stale pool and disk sources.** Pools and Physical Disks respect the current filters and keep last-known SMART data, temperatures and faults visible. Pool details flag stale member disks under Worth checking even when the pool is current.
- **Long node names fit in the Storage Pools filter.** The dropdown and selected value wrap while keeping the clear button visible.
- **Matching sensor labels stay separate in Machines.** Update Pulse and the host agent to distinguish new readings from separate NVMe drives, memory modules and fan controllers by chip address. Older samples may still be mixed.
- **Large NVMe counters preserve SMART data.** The updated host agent keeps health, temperature, wear and media-error warnings. Disk details label capped counters At or above reporting limit.

## Proxmox, PBS and backups

- **Proxmox Overview names affected clusters and nodes.** Failed collection leaves last-known node and guest readings visible. A stale linked agent leaves current VE readings intact.
- **Mail Gateway shows collection and service health.** The table and drawer name affected gateways and retain uptime, mail and queue readings. Unhealthy connections lose their green status, and search finds agent and identity hostnames again.
- **Ceph clarifies health and monitor counts.** Filter for Unknown or search for stale data. The Monitors column distinguishes reported or running monitors from confirmed quorum.
- **Backup Servers keeps readable PBS details during failures.** Capacity, deduplication, fill forecasts and job results remain visible with the error. Retained jobs say Last report, unread datastores say Unavailable, and unhealthy connections lose green status.
- **Replication keeps jobs and open details visible after a failed refresh.** The banner names affected nodes. Old schedules show the last reported time and unconfirmed completion. Current schedules say how late a job is.
- **Backup Coverage explains gaps.** Unprotected workloads show reasons such as Only guest snapshots. Old totals say Protected at last read and keep known exceptions visible.
- **Backup Jobs distinguishes empty from incomplete history.** A complete read with zero jobs says No jobs recorded. An incomplete read with no results says No outcomes observed.
- **Backup colours follow each guest's settings.** Workloads and guest details use the guest's own Fresh Hours and Stale Hours where set.
- **Backup setting changes get a catch-up scan.** If a Proxmox or PBS scan is already running when you save, the next scan stays due. Discovery and archive work hold up less unrelated monitoring.
- **Proxmox and PBS polls use less temporary memory.** VE reuses storage and guest network data. PBS reads node status once and closes each datastore response before fetching the next.
- **Proxmox peer temperatures work with either existing root SSH key.** The host agent tries both keys when present and logs failures. Optional SSH reads stay within the remaining poll budget, up to 10 seconds.
- **PBS edits preserve disabled collectors.** Debug logs explain why a scan was skipped. The edit dialog still omits the backup switch. If you need to enable it, use the API steps in PBS Help to keep the saved token secret.

## TrueNAS, vSphere and Docker

- **TrueNAS names stale systems across its tabs.** Overview shows when affected systems last reported or counts affected alerts. Storage, Protection and details retain last-known values and faults. A linked agent can still supply fresh host readings.
- **TrueNAS CORE counts each whole disk once.** Live Disk I/O and History skip partition entries when the parent disk is listed. If the total is still unavailable, the drawer explains missing or mismatched samples and names missing devices where possible.
- **vSphere Health explains missing or old alarms.** Overview stays available if alarms fail to load. Retry Health in place, see the last readable alarms and distinguish degraded collection from a confirmed empty list.
- **vSphere names affected vCenters.** Hosts show last-reported power and collection errors. Datastores, Networks and Activity name stale sources. Networks counts attached VMs separately even when they share a name.
- **Docker names hosts with old readings.** Banners cover Applications, Images, Networks, unified Storage and Swarm managers. The host drawer retains known faults in Overview and Manage and labels unreported network rates as unavailable.
- **Docker Applications shows confirmed health.** Compose shows Running when all containers report running and Healthy when checks confirm it. Uncertain or old service checks lose green status and retain the last latency and known failures.
- **Docker Containers shows active alerts alongside health.** Rows show the highest severity and alert type. Use Active alerts to see only affected containers.
- **Docker blocks unsafe in-place updates before changing anything.** Pulse checks for auto-remove, anonymous volumes and shared container networking. It stops before pulling or stopping the container if dependencies cannot be checked.
- **Failed Docker updates show whether the original was restored.** Safe excerpts from crash logs or health checks explain the failure. Pulse keeps the original available until it verifies the replacement is running and healthy.
- **Recreated containers pick up the new image's defaults.** Pulse preserves explicit container settings and can use the agent host's saved registry credentials to pull private images.
- **Docker update badges show the real check age.** Cached checks keep their original time. Pinned and locally built images have neutral labels, and keyboard or touch can open status details without opening the row.
- **Docker deployment and log screens explain failures inline.** Applications shows post-deploy observations, recent activity ages, retry guidance and live log status. The host Manage tab shows why an update command failed and when a check is busy.

## Install, updates and agents

- **The v6 installer recognises existing v5 servers.** For a manual systemd or Proxmox LXC upgrade, use the installer from the v6 release you're installing. The old v5 `/bin/update` helper ignores version pins.
- **Older agents can upgrade without hanging on the installed binary.** Use the agent installer served by this release to keep the saved token and ID. The v6 Upgrade Guide lists affected older servers and recovery steps.
- **Update checks can be retried from the banner.** The banner shows when instructions or readiness checks failed to load. Pro Docker commands stay available after refreshing the page, with copy feedback.
- **Update dialogs keep key controls in reach.** Start Update stays visible while warnings scroll. A stall shows the last step, percentage and live elapsed time. Failures keep View History and Reload Page available.
- **Low-memory update risks are shown before starting.** The in-app dialog points small hosts and LXCs to manual update steps. Updater logs explain when a temporary backup disappears and record the previous version.
- **Host agents send metrics sooner when package checks are slow.** Package update and cleanup checks run in the background. Package status stays unknown until a result arrives.
- **Agent health lists registered modules only.** Status messages from unknown modules no longer add them to the health report.

## Pulse Pro, AI and hosted

- **Community Settings shows the available team controls.** Data & Reports, Roles, Users, Audit Log, Audit Webhooks and agent profile management are visible as locked features where relevant.
- **Pro shows and enforces its three named seats.** Settings → Security → Users shows usage. At the limit, admins can still edit existing users' roles or clear roles to free a seat. Lifetime and grandfathered plans keep unlimited seats.
- **Paid features point to the right build.** Plans & Billing explains the Pulse Pro build requirement. Licensed Community installs can open the Plan tab from Patrol or Audit and get the in-app switch, Docker commands or download.
- **Admins see failed subscription payments.** The dashboard and Plans & Billing show the grace deadline when available and where to update the payment method. Plans Help documents the 14-day failed-payment grace period.
- **Plans Help explains pre-v6 renewals.** If a renewal email includes a new key, apply it within seven days. On Pulse 6, use Manual key recovery once to move to automatic renewal.
- **Cloud Companion is available in Preview builds.** Pro and Business users can set up off-site outage and recovery alerts in Settings → System → Cloud Companion or opt into remote browser access with revocable links and their usual Pulse login.
- **Patrol setup works with scheduled scans off.** Configure a provider and check the model before enabling scans. Alert-backed findings still appear in the Inbox.
- **An empty Patrol Inbox explains what was checked.** It distinguishes disabled scans, setup, pending or failed runs and stale coverage. A healthy verdict needs a fresh run that checked resources. History corrects older zero-resource verdicts.
- **Patrol shows nearly full filesystems and backup status.** The Inbox and run history show the mount, usage and threshold even without a new finding. Findings include protection status where available.
- **Patrol uses tools and probes relevant to each check.** It selects tools based on configured integrations and observed resources. Scoped checks only probe the selected guests. Saved investigations retain the latest 200 messages.
- **Patrol tracks AI spend more accurately.** Budgets count tokens from interrupted Anthropic streams and context retries without double counting. Estimates use model-specific prompt cache rates where available.
- **Custom OpenAI-compatible providers can list their own models.** Pulse accepts unfamiliar IDs, valid buffered replies and reported context limits. Readiness checks use the standard model list without custom gateway headers.

## Monitoring and service health

- **Availability Table and Fleet name affected checks.** Stale results, unknown freshness and unresolved or ambiguous matches show why a check needs attention. The last latency or failure stays visible alongside reporting location counts.
- **Kubernetes names stale or degraded clusters across tabs.** Tables, drawers and search show collection errors. Cluster totals distinguish confirmed healthy nodes, pods and deployments from those needing attention or with unknown health.
- **Kubernetes explains node and quota gaps.** Node rows show readiness reasons and active alerts. ResourceQuota distinguishes missing usage or limits from a measured zero.
- **Polling resumes sooner and loses less queued work.** Monitoring resumes as soon as a configuration reload finishes draining. Cancelled workers leave unstarted polls due, and removed targets free waiting slots without being contacted.
- **Slow work blocks fewer monitoring paths.** Availability planning and saves hold up less Proxmox and alert work. Inventory reads and logging hold up fewer TrueNAS and vSphere results, agent reports, Docker commands and dashboard updates.
- **The External watchdog detects blocked polling.** It signals when all active polls stop progressing or both regular poll cycles stay blocked past their time limit and grace period. A single slow poll leaves it healthy while others complete.
- **The watchdog detects blocked agent reports.** It signals after three minutes without another host, Docker or Kubernetes report completing while a report is stuck. Idle intake stays healthy, and retry delays or removed polls cannot mask a polling stall.
- **Watchdog status keeps the last confirmed heartbeat.** Incomplete refreshes preserve overdue warnings. Interruption times are shown in UTC. Signals continue during checkpoint writes, and a failed write raises a local alert.
- **Prometheus shows where monitoring is stuck.** Gauges cover planning, work after planning, overdue claims, unfinished agent reports, connection-alert checks and notification health checks. Availability can distinguish a failed list read from an empty list.
- **Prometheus distinguishes partial and failed polls.** PBS and Mail Gateway show partial results. TrueNAS and vSphere show in-flight work and distinguish published data from failure. Socket and DNS timeouts count as deadlines, separately from cancellations.
- **Prometheus Help distinguishes scrape gaps from outages.** Example rules cover HTTP errors, overdue polls and open retry breakers while checking scrape freshness. Scheduler Health and Recovery Help explain how to verify progress in the affected workspace.
- **Optional guest memory reads back off.** If a Proxmox `/proc/meminfo` read may still be running and no earlier sample exists, Pulse waits five minutes before trying again, reducing repeated pauses of other guest reads.

## Security

- **The security banner reflects what Pulse can verify.** It recognises HTTPS through trusted reverse proxies, explains when authentication is off, and lists the checks behind the score. Dismissal durations are accessible by keyboard and touch.
- **Agent credentials stay with the authorised host and workspace.** Enrollment, host binding and command-runner rotation recheck access. Ambiguous, replaced or revoked credentials cannot read probe secrets or self-uninstall an agent.
- **Proxmox auto-registration preserves concurrent edits.** Saving rechecks token access, endpoint and TLS settings. Failed attempts preserve the saved connection, and simultaneous PBS registrations avoid duplicates.
- **Credential changes survive reloads and interrupted restores.** Login changes preserve other settings. Superseded tokens stay blocked while a restored token list loads.
- **Unsafe settings files are rejected.** Pulse preserves saved configuration if a write exceeds its size limit and rejects files that could hang a read or backups with conflicting system settings.
- **Assistant and Patrol respect workspace boundaries.** Requests stop if Pulse cannot resolve the requested workspace.
- **Telemetry opt-out stops pending failure reports.** The setting holds across imports and reloads. Opting back in excludes activity from the opted-out period.
- **Telemetry preview leaves saved state alone.** Settings → System → General shows counts from loaded workspaces without creating an install ID. Opted-in reports count days of Map topology use through the API, CLI and MCP without sending topology contents.
- **Rendered Markdown and chat use an updated HTML sanitizer.** The DOMPurify update addresses security advisories.
- **SSO Help explains same-host connection failures.** If your identity provider is reachable only by loopback or link-local address, use local login until it has a reachable LAN or container-network address and final HTTPS URL.
- **Agent Security Help documents host-local opt-outs.** You can turn off Proxmox peer SSH temperature reads or Docker registry credential access on the agent host. These switches stay local to that host.

## Other improvements

- **Screen readers can find platform headings in more states.** Proxmox, Docker, Kubernetes, TrueNAS, vSphere, Machines and Availability have named headings even when empty or showing errors.
- **Dashboard refreshes do less work on large inventories.** Pulse patches changed rows and leaves the rest in place. System Logs keeps routine connection events brief and includes useful origin details for rejected browser connections.
- **Read-only history leaves the database untouched.** Pulse can query existing SQLite history, including older formats, before the first write.
- **API Help covers more operational tasks.** It documents resource storage, timeline and filters, Proxmox and PBS backup reads, Actions, Docker log streaming, notification destinations, alert intent policies and update settings.
- **Auto-Update Help explains which updater runs.** It covers Community timers, the built-in Pro updater, explicit Preview opt-in, unsupported installs and the host switch that disables unattended updates.
- **Issue forms use evidence you already have.** Reports for missing LXC filesystems ask for the agent profile and helper status. You can report a stalled upgrade without retrying, and general prerelease feedback goes to Discussions.

## Known issues

- **Guest freezes and unexpected Windows guest restarts remain unresolved.** If you stopped monitoring after either happened, leave it stopped. Do not restart monitoring solely to test this release or a beta.
- **Stop Pulse before freeze-enabled backups and confirm polling stopped.** Monitoring and alerts pause. Even after an OK backup, resume only after checking that the guest thawed, every backed-up filesystem accepts new writes and workloads operate normally.
- **Resume only services and timers that were active before the backup.** Avoid hooks that ignore failed stops or failed or unanswered thaw checks. On Kubernetes, preserve Pulse's persistent storage and prevent replacement pods during the pause.
- **Guests can freeze without a VM lock.** Replication, cloning a running VM and importing disks can freeze guests. A read already in progress can interfere with thaw. Avoid manual guest-agent probes during backup, freeze or thaw.
- **Some Windows guests still lack Proxmox disk readings.** Use working Machines readings or check inside Windows. Keep existing agents and avoid guest restarts or forced probes solely to recover a reading.
- **Elevated memory use and out-of-memory stops are still reported.** Stage upgrades if pressure rises or readings stop. Compare LXC memory and swap at similar uptime, workload and limits. Keep samples separate across restarts or counter resets.
- **Use existing logs after memory stops or host lockups.** Keep Proxmox host kernel and Pulse logs private. Leave affected agents or Patrol disabled if paused. Avoid restarts, heap dumps or GPU load changes solely to reproduce the problem.
- **LXC updates can still stall during extraction.** Save the last updater output and check free disk space and whether `/tmp` is RAM-backed. If you need to update manually, back up and stop Pulse first. Avoid retrying solely to reproduce the stall.
- **Windows agent updates can fail with Access is denied on a `.tmp` file.** If an update is needed, use Agent Doctor with a Pulse HTTPS address Windows trusts. Keep endpoint protection enabled and preserve enrollment.
- **Agent updates can leave the privileged helper behind.** Use installer maintenance if you need a helper fix. If an older ARMv6 agent offers ARMv7, update manually for ARMv6 and keep its ID and enrollment.
- **TrueNAS CORE can still lack pool capacity or Disk I/O.** Check capacity in TrueNAS Storage and whole-host I/O in TrueNAS Reporting. Keep the current API key and permissions.
- **A stalled dashboard can still coincide with a healthy server response.** If readings stop advancing, check polling, agent readings and alerts separately in Troubleshooting before relying on the dashboard again.

## Before you upgrade

- Windows Unified Agent binaries are not Authenticode-signed while SignPath remains unavailable and may show an Unknown Publisher warning. Verify downloads with the published checksums and detached signatures.
- Pulse Mobile is being retired on 31 March 2027. It keeps working until then. For alerts on your phone afterwards, add an ntfy, Gotify, or Pushover destination, and open Pulse in your phone's browser. Relay is no longer sold, and existing Relay subscribers now have Pro features at their current price. This candidate does not require a companion mobile release.
- The rollback target is stable `v6.10.0`. On systemd and Proxmox LXC installs, use this command only when `/bin/update` was installed by the Pulse server installer: `sudo /bin/update --version v6.10.0` to return to the previous stable release. For Docker Compose, pin `rcourtman/pulse:6.10.0` and recreate the container.
