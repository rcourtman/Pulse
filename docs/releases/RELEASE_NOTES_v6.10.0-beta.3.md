# Pulse v6.10.0-beta.3 Release Notes

This beta follows `v6.10.0-beta.2` on the way to stable `v6.10.0`. Stable `v6.9.0` remains the rollback target.

Pulse adds a service-check page with DNS testing, incident chart zoom and a preview Map with live activity. Backup views retain readable results when sources fail, dashboards flag stale readings, and polling recovery and access controls are stronger.

## Highlights

- Availability now has its own page in the main navigation to add, edit, test and pause service checks.
- Resource drawer History now lets you drag to zoom into an incident or select a custom time window.
- Proxmox Workloads now keeps guest chart history through live migration on VE 9.3 and separates guests that reuse a VM ID.

## What's improved

- **Availability charts outages and response times.** Open a check’s Overview for a status timeline and latency over 24 hours, 7 days, 30 days or 1 year. Table and Fleet choices persist, old Machines links redirect, and G then C opens the page.
- **Map is available as a preview.** Find it first in the main navigation. Switch between host and role layouts, search folded resources, filter problems, inspect groups and networks, and pan or zoom. Layout and density choices are remembered.
- **Map shows live network and disk activity.** Live traffic identifies busy resources. Hosts show link speed, saturation, down links, CPU, memory, temperature, physical disks and pool warnings. Old rates drop out.
- **Map shows service connections.** Published & routed lists ports and proxy routes, including Caddy and Kubernetes Ingress. Hover highlights shared Docker mounts and observed internal peers. A bottom inspector keeps details clear of the diagram.
- **Map adds hardware and sharing controls.** Hosts and workloads can show accelerator badges. Use / to search and + or - to zoom, export either layout as an image, or enable Hide names to conceal names and clear identifying filters.
- **Machines → VMs is available as a preview.** Browse reported Libvirt/KVM and XCP-ng guests by host, state or name. Live updates preserve guest state and vCPU counts.
- **Resource drawers make status easier to read.** The time range sits beside the tabs, healthy drawers summarize passing checks, and repeated status messages are trimmed. Viewers can read saved Manage settings and open or copy web links.
- **Workloads and Machines flag stale telemetry.** Rows, filters, search and drawers identify affected guests and hosts, including grouped nodes and standalone VMs. Old metrics become last known, static disk sizes remain, and fresh agent disks can stay live.
- **What’s New is easier to scan and reopen.** Expand longer sections or reopen the dialog from the footer version or Settings → System → Updates.

## Alerts and notifications

- **Alerts Overview adds search and severity filters.** System-wide alert cards also explain why resource-specific controls are unavailable.
- **Threshold controls work more reliably.** Loading states, sticky Save Changes and Discard controls, working bulk-edit dialogs and disabled sliders for metrics set to Off make changes clearer.
- **Schedule validates Quiet Hours before saving.** Missing times or days are flagged, saved timezones stay intact, and cooldown and hourly limits stay within supported bounds. Grouping and escalation controls remain visible.
- **Maintenance and automatic-action windows validate times.** Resource controls flag missing or invalid start and end times, require days and a timezone for recurring maintenance, and prevent saves until corrected.
- **PBS alerts use the right readings.** CPU thresholds use the displayed percentage, and rolling alerts use the backup server’s own history rather than linked agents or same-named servers.
- **Connection alerts stay ordered under load.** Slow checks apply results in order while notification health checks leave monitoring running.
- **Successful sends can recover recent missed notifications.** Eligible failures for the same saved destination return to the queue, including after a Pulse restart.
- **Resolved notifications retain the firing severity for each destination.** An alert that drops quietly from critical to warning can resolve as critical. Match automations by alert ID for compatibility with older deliveries.
- **Certificate failures stop retrying.** Email and Webhook tests identify trust problems and give guidance for the affected destination.
- **Delivery health shows every active failure cause.** See suggested fixes alongside live queue counts. Queue IDs connect delivery, retry and test records, while logs and the dead-letter list retain failure details.
- **Alert controls are easier to see and use.** Destination forms, SMART rules, history, sliders and banners have clearer contrast, keyboard focus and error messages. History opens its frequency chart at the latest period.
- **Alert recovery handles oversized saved state safely.** After a storage failure, Pulse restores active alerts from its database and journal without treating a partial recovery file as a complete list.

## Disks and storage

- **Slow Proxmox storage gets the configured timeout.** Backup listings on slow mounts can wait beyond the old 10-second cutoff. Timeouts are distinguished from permission denials.
- **Small capacity readings keep their scale.** Proxmox and PBS disk and memory percentages stay accurate in Resources and AI reads. Proxmox Nodes bars and Trends show small values to two decimal places.
- **Nearly full node disks stay visible.** Proxmox Nodes uses the fullest reported filesystem in its compact disk bar.
- **Ceph separates quorum, services and reading health.** Unknown or stale clusters leave Healthy. Last-known quorum, services and capacity remain visible without plotting old readings as live samples.
- **Physical Disks uses recognizable host names.** Search by the matched node name and hover for a differing reported name. Pool, array and filesystem usage have clearer labels.
- **Physical Disks flags old readings.** Stale disks rise above healthy ones, retained temperature and life readings are marked, and fresh history is withheld until collection resumes. Existing failure warnings remain.
- **Storage Pools marks stale capacity and health.** Tables, filters, groups, search and drawers identify old readings, including merged records and linked disk temperatures, while keeping known faults visible.
- **Unraid faults show on collapsed Machines rows.** Severity and a short reason remain visible, with the full explanation in the tooltip and expanded details.
- **Monitoring tables are more readable.** Disk temperature labels, usage bars, tooltips and I/O cells have clearer contrast in light and dark themes.

## Proxmox, PBS and backups

- **Backups keeps readable restore points.** Retry only the failed source and keep the selected inspection open. Matching stays unchecked when guest inventory is unavailable, and an empty readable peer leaves other results intact.
- **Backups identifies the failing reader.** Warnings name the saved Proxmox or direct PBS connection, separate denied access from connection failures, and explain when the list is still being checked.
- **Coverage explains its rating.** Checking and Not evaluated stay outside the rated total. Exception filters can be cleared, the newest backup’s age reflects the listed results, and protection status can be retried separately.
- **Backup Jobs preserves selected-day warnings.** By date shows that day’s restore points and explains undated entries. Running backups show In progress. Help explains direct PBS’s fixed seven-day verification window.
- **Backup Servers distinguishes listings from complete coverage.** Counts describe entries Pulse could list, unread counts stay unavailable, and failed datastore jobs affect server status.
- **PBS removes stores after a complete empty read.** Deleted or excluded datastores leave Storage. Timeouts cannot publish an incomplete list as healthy, and paused PBS or Mail Gateway connections stop recording poll successes.
- **Backup views flag stale source readings.** Coverage, restore points, PBS capacity and forecasts identify affected PVE or PBS connections while retaining known protection failures and verification errors.
- **Proxmox Nodes explains reading problems.** Stale data, API errors and degraded connections have distinct labels. Trends uses the recorded node history even when another resource shares its name or ID.
- **Replication keeps identity and freshness visible.** Search stays broad until a job is selected by guest and connection. Stale jobs leave Healthy while last-polled details and reported failures remain visible.
- **Cluster refreshes respect edits and pauses.** Member checks retain the address tested. Canceled discovery cannot overwrite saved settings, overlapping edits survive, and failed refreshes are reported.
- **Startup outages recover independently.** Proxmox providers and Mail Gateway retry without blocking peers. Infrastructure and Scheduler Health show startup errors, and connections need a successful first poll before appearing healthy.
- **Mail Gateway reconciles mail and queue readings.** The Mail tab loads in place, renders the spam histogram and explains quarantine counts and degradation. Stale gateways leave Healthy while known queue faults remain visible.

## TrueNAS, vSphere and Docker

- **TrueNAS Storage counts matching rows.** Status and storage-type totals include matching datasets beneath a degraded pool.
- **TrueNAS labels old readings throughout its views.** Systems, storage, apps, shares and Protection retain faults alongside stale labels. Old protection records leave Healthy and Running until fresh readings arrive.
- **TrueNAS refreshes respect timeouts and edits.** Valid edits can retain cached readings until a new poll. Invalid replacements stop the old connection, and repaired or re-enabled connections poll promptly.
- **vSphere distinguishes stale and missing readings.** Datastores, hosts, networks and activity flag old data. Fresh vCenter updates take priority, absent capacity stays unavailable, and known alarms remain visible.
- **Removed connections stay removed.** TrueNAS and vSphere discard late results from paused, deleted or replaced connections. Canceled work cannot start another callback or record a false failure during shutdown.
- **Partial inventory stays useful.** Proxmox and vSphere keep readable workloads and search results visible while naming connections with missing inventory.
- **Docker Applications adds search and health filters.** Find Compose apps, open details and spot failed HTTP checks. Host names, image labels and action columns are clearer.
- **Docker filters match each tab.** Images filters updates, Storage filters active or reclaimable items, and Networks filters networks in use. Readiness views reuse inventory on larger installations.
- **Docker labels old inventory.** Compose apps, Swarm, Images, Storage and Networks retain counts and failures with stale warnings. Affected networks move into Attention.
- **Platform alerts show source freshness.** Docker, Kubernetes, TrueNAS and vSphere alert tables and details retain the last severity while warning when collection falls behind.

## Install, updates and agents

- **Update checks appear before installation.** The banner and confirmation dialog show warnings and blockers, including for manual Docker updates. Blocking checks disable in-app installation until resolved.
- **Windows agent updates avoid a file-in-use failure.** Downloads finish saving through the existing file handle. Agent Doctor repair still needs a Pulse HTTPS address whose certificate Windows trusts.
- **Manual updates preserve Proxmox setup.** Keep an intentional opt-out by including --disable-proxmox again with --update.
- **Agent Doctor explains the affected installation.** See reported and target versions, OS and profile. After generating a token, copy the repair command from that agent’s details.
- **Agent installation controls are easier to find.** Standalone management opens the installer for the detected profile, keeps the token and command visible, and shows uninstall commands for the detected OS.
- **Locked Docker actions offer Enable remote commands.** Admins can open it from Update, Start, Stop or Restart and continue after the agent reconnects. Least-privilege hosts are directed to Agent Doctor.
- **Unraid updates check boot configuration before stopping.** Unsupported custom startup entries produce a specific explanation while the existing agent keeps running.
- **Pulse detects more container memory limits.** Delegated and inherited cgroup mounts supply visible caps, including in Proxmox LXCs.
- **Install Help states server resource needs.** Start with 1 to 2 vCPUs, 1 GiB RAM and 4 GiB disk. Keep at least 1.2 GiB free for an in-place upgrade.
- **Upgrade Help checks collection after installation.** It covers persistent container storage, fresh polls for each connection and new agent readings. Community-script containers have separate updater guidance.

## Pulse Pro, AI and hosted

- **Background Patrol proposals stay open for 24 hours.** New and refreshed plans allow more review time. Running a fix still requires current conditions and permissions to pass.
- **Patrol allows slow summaries to finish.** Local and OpenAI-compatible providers use the investigation timeout for final responses. Overdue runs are recorded as timed out.
- **Patrol Inbox loads beyond the first 50 findings.** Counts match pagination, weekly digests reflect the active automation mode, and Watch only describes reviewing issues.
- **Assistant and Patrol respect current access.** Session ownership, finding controls, actions and raw tool output follow permissions. File, URL, query and command tools enforce tighter read-only boundaries and limits.
- **AI credentials stay with their saved provider.** Changing a server address requires credentials for the new destination. Errors and tool results reveal less sensitive data.
- **Hosted access follows membership changes.** Promotions, demotions and removals sync to workspaces. Old sign-in links cannot restore access after removal.

## Monitoring and service health

- **DNS checks test actual resolution.** Availability queries Pi-hole, AdGuard or another resolver and can require an expected answer. Pulse Pro can run checks from remote agents, distinguishing wrong answers from unreachable resolvers.
- **HTTPS checks expose certificate controls.** Pin a fingerprint or explicitly allow an unverified certificate. Failed tests can show the certificate fingerprint presented.
- **Availability respects current settings.** Canceled probes cannot create false outages or revive paused, edited or deleted checks. Resumed remote checks receive a fresh reporting window.
- **A Proxmox lock conflict no longer stalls collection.** It could stop VE, PBS and Mail Gateway polls and queue agent reports while the dashboard still answered.
- **Slow logging no longer blocks monitoring progress.** History expiry, agent cleanup, offline notices and routine debug logs release shared locks before logging so peer polls, reports and history writes can continue.
- **Scheduled polls retain their turn.** Due work stays eligible, earlier tasks wake idle workers, and slow polls hold one slot. Workers survive task crashes, retries respect backoff, and success clears old terminal failures.
- **Retired polling stops promptly.** Removed or replaced monitors abandon planning, release reserved worker slots and stop old work between provider reads.
- **Scheduler Health explains overdue work.** See queued and unfinished planning time, partial reads, recent errors and retry context by connection. Same-named connections no longer mask each other.
- **Prometheus separates queued, running and failed polls.** Overdue and retry values age between results. Stopped queues and retired failure series disappear, and agent request completions can reveal stalled reporting.
- **External watchdog status stays current.** Signals continue while local alerts block. Recovery clears old stall alerts, delivery errors have their own status, and replacement endpoints start with fresh timestamps.
- **Dashboard headers distinguish loading from stalled updates.** Waiting for data remains until the first snapshot. Updates stalled can appear even with a connected live channel and clears when progress resumes.
- **Large inventories use less temporary memory.** Guest and backup polling, PBS matching, Recovery, agent checks, broadcasts and scheduler reads copy less data. History reuses expired space and guest history writes are batched.

## Security

- **Proxmox VE 9+ setup omits guest file-read permission.** Setup Doctor can remove the old grant. Disabled Linux file commands are skipped without pausing other reads. Ballooning or an existing agent can supply memory detail.
- **Saved Proxmox and PBS connections stay protected.** Discovery honors certificate pins and credential scope. Cluster merging checks both endpoints, and changed Proxmox addresses require credentials for the new destination.
- **Configuration imports respect workspace access.** Scoped imports cannot replace protected credentials or tokens. Imported destinations receive the same checks as saved settings, and SSO changes reload safely.
- **Monitoring-only agents retain command limits.** Windows startup, Docker updates and settings enforce the profile. Host, Docker, Kubernetes and Ceph reports stay tied to their owning tokens and workspaces.
- **Remote actions stay on the authorized resource.** Sessions check agent ownership, offline linked agents cannot redirect commands to a same-named host, and log reads stay inside allowed paths.
- **Sensitive changes recheck access.** Credential rotation ends admin sessions. Alert policy and history changes require management rights or alert-write permission, SSH setup requires admin access, and token and workspace limits stay enforced.
- **SSO identities stay bound to their provider.** Group mapping changes remove outdated grants. Unverified OIDC emails cannot satisfy email or domain restrictions.
- **Browser session protections recover safely.** Expired CSRF cookies refresh on page reads, cookie lifetimes are bounded, and login lockout and credential checks are stricter.
- **Oversized inputs have tighter limits.** Agent reports, alert settings, inventories, downloads and live requests are bounded. History, backup alerts and Recovery remain scoped to the right resources and workspaces.
- **Notification secrets stay with saved destinations.** SMTP, Webhook and Apprise validate destination changes. Redirects cannot send saved credentials or alert content outside the original destination.
- **Installers protect certificates and local privileges.** Server certificate pins apply throughout downloads. Linux agent executables remain root-owned while service accounts own their state, with safer temporary staging.
- **Hosted audit records use the signed-in actor.** Oversized entries are bounded and callers cannot substitute another identity.

## Other improvements

- **Kubernetes marks stale objects throughout inventory.** Clusters, nodes, workloads, autoscalers, services, networking, storage, configuration, policy and events flag old readings while preserving failures and event severity.
- **Kubernetes Review opens affected workloads.** Cluster and namespace filters persist, degraded autoscalers are included, and Workloads adds Kind. Filtered Workloads, Services and Configuration views hide empty tables.
- **Kubernetes filters fit each table.** Events, Services, Storage and Configuration use relevant categories. Metadata-only ConfigMaps and Secrets collapse, and event messages have more space.
- **Infrastructure is easier to search.** Discovery sits above connected systems. Coverage includes Docker, Kubernetes and cluster host telemetry, standalone rows link to Machines, and profiles group by OS.
- **Proxmox editing puts saved settings first.** Edit cluster names directly, expand healthy members and setup scripts as needed, and find Pulse Agent options above Save changes.
- **Settings and logs are easier to navigate.** Search recognizes more terms, tabs open at the top, Diagnostics shows readable uptime, and System Logs can filter and wrap long lines.
- **Docs is easier to browse.** Filter the index, use contents or Back to Pulse, and open .md links in the reader. Broken links are repaired, with updated guides for access rules, Telegram formatting, Ceph alerts and delivery troubleshooting.
- **Keyboard navigation reaches more controls.** Cmd/Ctrl+K toggles the command palette, including Actions, Docs, themes and kiosk mode. G shortcuts work with type-to-search, and focus is clearer across forms and tables.
- **Sign-in preserves failed-attempt usernames.** Failed session checks link to Help, unconfirmed SSO returns explain the problem, and Authentication explains how to reveal the hidden local form.
- **SSO setup preserves registration details.** Saved OIDC callbacks and disabled SAML provider URLs remain available. Tests flag unreadable certificates, and group rules keep punctuation while flagging invalid mappings or missing scopes.
- **Access dialogs explain consequences.** API Access shows token use and copy recovery, Audit Log separates outcomes from integrity checks, Sharing and role deletion explain access changes, full workspace names remain visible, and invite declines ask first.
- **History Help distinguishes device data from resumed polling.** A chart can contain device readings from a Pulse outage. Use fresh live readings to confirm collection, and consult remote-site guidance for Proxmox and PBS traffic.

## Known issues

- **Guest freezes and unexpected Windows guest restarts remain unresolved.** If monitoring was stopped after a guest froze, do not restart it solely to test this release or a beta.
- **Stop Pulse before freeze-enabled backups.** Confirm polling stopped. An OK backup does not prove thaw. Verify thaw, fresh writes on every backed-up filesystem and normal workload operation before resuming. Monitoring and alerts pause while stopped.
- **Restore only previously active services and timers.** Avoid hooks that ignore failed stops or resume after failed or unanswered thaw checks. On Kubernetes, preserve Pulse storage and prevent controllers from replacing stopped pods.
- **Guests can freeze without a VM lock.** Cloning a running VM or importing disks can freeze it. Reads already in progress can interfere with thaw. Avoid manual guest-agent probes during freeze or thaw.
- **Some Windows guests still lack Proxmox disk readings.** Use working Machines readings or check in Windows. Keep existing agents and avoid guest restarts or forced probes solely to recover readings.
- **Elevated memory use and out-of-memory stops remain reported.** Stage upgrades if pressure rises or readings stop. Compare LXC memory and swap at similar uptime, workload and limits, keeping readings separate across restarts and counter resets.
- **Use existing logs after memory stops or host lockups.** Check Proxmox host kernel and Pulse logs privately. Leave affected agents or Patrol disabled if paused. Avoid restarts, heap dumps or GPU load changes solely to reproduce the problem.
- **An LXC update hang with high CPU remains under investigation.** If affected, keep the updater’s last output and existing logs. Do not repeat the hanging update solely to reproduce it.
- **Check agent and helper versions after updating.** Use installer maintenance if the helper stayed old. If an older ARMv6 agent offers ARMv7, update manually for ARMv6 while keeping its ID and enrollment.
- **Earlier Alert History gaps cannot be recreated.** Keep existing logs and delivery records after a storage failure, even once history storage recovers.
- **TrueNAS CORE can still lack pool capacity or Disk I/O.** Check Storage and whole-host Reporting in TrueNAS. Keep the existing API key and permissions.

## Before you upgrade

- Windows Unified Agent binaries are not Authenticode-signed while SignPath remains unavailable and may show an Unknown Publisher warning. Verify downloads with the published checksums and detached signatures.
- Pulse Mobile is being retired on 31 March 2027. It keeps working until then. For alerts on your phone afterwards, add an ntfy, Gotify, or Pushover destination, and open Pulse in your phone's browser. Relay is no longer sold, and existing Relay subscribers now have Pro features at their current price. This candidate does not require a companion mobile release.
- The rollback target is stable `v6.9.0`. On systemd and Proxmox LXC installs, use this command only when `/bin/update` was installed by the Pulse server installer: `sudo /bin/update --version v6.9.0` to return to the previous stable release. For Docker Compose, pin `rcourtman/pulse:6.9.0` and recreate the container.
