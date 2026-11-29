# Pulse v6.10.0-beta.3 Release Notes

This beta follows `v6.10.0-beta.2` on the way to stable `v6.10.0`. Stable `v6.9.0` remains the rollback target.

Pulse gives service checks their own page and adds DNS monitoring. You can zoom into a chart to investigate a specific time, see which readings have gone stale, and keep Proxmox VE 9.3 guest history through live migration. Backup views keep the results Pulse could read.

## Highlights

- Availability now lets you add, edit, test and pause service checks from its own page in the main navigation.
- Availability’s DNS resolver check queries Pi-hole, AdGuard and other resolvers directly and can verify an expected answer.
- Proxmox Workloads keeps guest chart history through live migration on VE 9.3 and separates guests that reuse a VM ID.

## What's improved

- **History charts zoom into a time window.** Drag across a chart on desktop or use Select time window in a resource drawer. All charts in the drawer zoom together, and Reset zoom returns to live updates.
- **Availability charts outages and response times.** Open a check’s Overview for a status timeline and latency ranges over 24 hours, 7 days, 30 days or 1 year. Table and Fleet choices persist, and old Machines links redirect.
- **What’s New is easier to reopen.** Expand longer sections in the dialog or reopen it from the footer version or Settings → System → Updates.
- **Resource drawers put the time range beside the tabs.** Healthy drawers summarize passing checks, repeated status messages are trimmed, and viewers can read saved Manage settings and open or copy web addresses.
- **Map and Machines → VMs are available in preview builds.** VMs lists reported Libvirt/KVM and XCP-ng guests by host, state or name. Live updates preserve guest state and vCPU counts, and host links have clearer keyboard focus.
- **The preview Map opens from the first desktop tab.** Switch between host and role layouts, search folded resources, filter for problems, pan or zoom, and retry failed loads. Layout, density and live traffic settings are remembered.
- **The preview Map shows live network and disk activity.** Live traffic finds busy resources. Host views show link speed, saturation, down links, CPU, memory, temperatures, physical disks and pool warnings. Old rates drop out.
- **The preview Map shows how services connect.** Published & routed lists ports and proxy routes, including Caddy and Kubernetes Ingress. Inspect shared Docker mounts, observed peers and accelerator badges in the map.
- **The preview Map puts hover details in a bottom inspector.** Use keyboard shortcuts to search or zoom. Export either layout as an image, or use Hide names to conceal identifying details and clear searches and network filters.
- **Recovery keeps same-named Kubernetes volumes and TrueNAS datasets separate.** Backup and protection results stay with the cluster or appliance that reported them.

## Alerts and notifications

- **Alerts Overview can search and filter by severity.** Thresholds shows loading and keeps Save Changes and Discard in view. Alert History opens its frequency chart at the latest period on narrow screens.
- **Delivery health shows every recent failure cause.** Alerts Overview and Notifications show how many deliveries failed, stopped retrying, are queued, are sending or were delivered. Each failure category has its own guidance.
- **PBS CPU alerts use the displayed percentage.** Rolling alerts use the backup server’s own samples, so readings from linked agents or same-named servers do not affect the calculation.
- **Connection alert results stay in order.** Slow checks apply in order, and notification health checks can run while monitoring continues.
- **A successful send can recover recent missed notifications.** Eligible failures for the same saved destination can return to the queue, including after Pulse restarts.
- **Resolved notifications keep the severity that was sent.** Pulse uses the firing level recorded for each destination even if an alert drops in severity before clearing. Automations can match on alert ID across old and new versions.
- **Certificate failures stop retrying.** Email and Webhook tests explain certificate trust problems for the affected destination.
- **Delivery records are easier to match.** A queue ID ties together delivery, retry and test records. The delivery log keeps the original failure reason, and the list of failed deliveries summarizes what went wrong.
- **Alert controls are easier to read and operate.** SMART rules, destination forms, history and status banners have clearer contrast and keyboard focus. Quiet Hours gives timezone settings more room, and Apprise disables unavailable test actions.
- **Alerting Help explains how to trace a failure.** Compare an open alert’s live threshold readings with its saved message, then check delivery. Help also covers Telegram alerts that fail after a passing test and built-in Ceph health alerts.
- **Alert History keeps busy sources from crowding out others.** Retention limits prevent one noisy source from filling the history store. Pulse can restore other active alerts if an oversized record would otherwise block recovery.
- **Alert matching keeps sources separate.** A backup from another platform cannot clear a Proxmox guest’s backup-age alert. Removing a Docker host keeps other hosts’ and service checks’ alerts intact.

## Disks and storage

- **Slow Proxmox storage requests get the configured time.** Backup listings can wait beyond the old 10-second cutoff. Pulse reports timeouts separately from permission denials.
- **Small Proxmox and PBS readings keep their scale.** Disk and memory percentages retain their actual values in Resources and AI. Proxmox Nodes bars and Trends show small readings to two decimal places.
- **Proxmox Nodes shows the fullest filesystem.** The compact disk bar keeps a small disk near capacity visible.
- **Ceph distinguishes stale readings and unknown health.** Both stay out of Healthy. Tables retain last-known quorum, services and capacity, and drawers mark old readings without plotting them as live.
- **Physical Disks shows recognizable host names and stale readings.** Disks use the matched node name and label pool, array or filesystem usage. Rows and drawers flag old health and SMART readings while keeping reported faults visible.
- **Storage Pools marks retained readings as stale.** Tables and drawers identify old capacity and activity, keep reported faults visible and exclude stale pools from Healthy.
- **Unraid array faults are visible on collapsed Machines rows.** The row shows the fault severity. The status tooltip and expanded details explain why.

## Proxmox, PBS and backups

- **Proxmox VE 9.3 keeps same-named clusters separate.** Existing guests keep their identity on upgrade, and independent clusters and standalone nodes with matching names stay separate.
- **Backups keeps the restore points it could read.** Retry a failed source without leaving the open inspection. Guest matching stays unchecked when inventory is unavailable, and a readable source with no results leaves other points visible.
- **Backups names the reader that needs attention.** Warnings name the saved Proxmox or direct PBS connection and distinguish denied access, connection failures and a list that is still being checked.
- **Backup Coverage explains what counts.** Checking and Not evaluated stay outside the rated total. Remove exception filters, see the newest listed point’s age, or retry protection status separately. Show more controls have clearer focus.
- **Backup Jobs keeps warnings with the selected day.** Open By date for that day’s points or clear the date for undated entries. Running backups show In progress. Help explains direct PBS’s fixed seven-day verification window.
- **Backup Servers labels listing counts and capacity gaps.** Counts reflect the entries Pulse could list, unread counts and capacity show as unavailable, and failed datastore jobs affect server status.
- **Backups flags retained Proxmox and PBS data.** Coverage, Jobs, Servers and their details identify old readings. Stale records stay visible with their last known failures, and retained PBS capacity and forecasts are marked stale.
- **PBS removes datastores after a complete empty read.** Deleted or excluded stores leave Storage. Partial reads after a timeout stay out of Healthy, and paused PBS or Mail Gateway connections stop recording poll successes.
- **Proxmox Nodes shows reading status by name.** Stale readings, API errors and degraded connections have distinct labels. Trends uses the recorded node series when another resource shares its name or ID.
- **Replication keeps job identity and freshness visible.** Search stays broad until you select a job by guest and connection. Stale jobs leave Healthy, with last poll times and reported failures still visible.
- **Cluster refreshes respect saved edits and pauses.** Member checks stay with the address tested. Canceled or paused discovery leaves settings alone, overlapping edits are preserved, and failed refreshes are reported.
- **Mail Gateway shows startup errors and stale mail data.** It retries after startup outages and stays out of Healthy until a successful poll. The Mail tab loads in place, plots spam activity and explains queue, quarantine and degraded status.

## TrueNAS, vSphere and Docker

- **TrueNAS Storage counts matching rows.** Status and storage-type totals include matching datasets below a degraded pool.
- **TrueNAS marks old readings across its views.** Systems, storage, apps, shares and Protection flag retained values and preserve reported faults. Stale protection records leave Healthy and Running until fresh readings arrive.
- **TrueNAS refreshes respect timeouts and edits.** A valid edit can retain the last readings until a fresh poll. An invalid replacement stops use of the old connection, and repaired or re-enabled connections poll promptly.
- **vSphere flags stale datastores, hosts, networks and activity.** Fresh vCenter updates take priority, missing capacity shows as unavailable, and last-known alarms and failures stay visible. The early-access integration remains available.
- **TrueNAS and vSphere respect connection removal.** Late results cannot restore deleted or paused connections or overwrite replacements. Stopping Pulse no longer records canceled reads as failures.
- **Proxmox and vSphere keep readable workloads visible.** Workload lists and search name connections with missing inventory. Stale guests move into Attention, and details keep configured capacities and any fresh linked-agent readings.
- **Docker Applications can search and filter Compose apps.** Find apps by name or health, open details and spot failed HTTP checks. Hosts and Containers have clearer names, image labels and action columns.
- **Docker tabs use filters that fit their data.** Images can show updates, Storage can show active or reclaimable items, and Networks can show networks in use. Readiness lists reuse inventory on large setups.
- **Docker marks old inventory readings.** Compose apps, Swarm, Images, Storage and Networks flag stale data while retaining last-known counts and failures. Stale networks move into Attention.
- **Platform alerts flag stale source data.** Docker, Kubernetes, TrueNAS and vSphere alert tables and details keep the last severity visible when collection falls behind.

## Install, updates and agents

- **The update banner shows upgrade checks.** Expand the banner or open the confirmation dialog to see warnings and blockers. Automatic installation is disabled until blocking checks are resolved.
- **Windows agent updates avoid a file-in-use failure.** The updater finishes saving the download without reopening it. If Agent Doctor repair fails on certificates, use a Pulse HTTPS address whose certificate Windows trusts.
- **Manual updates keep the selected agent’s Proxmox setup.** If you deliberately opted out with `--disable-proxmox`, include it again with `--update`.
- **Agent Doctor shows details for the affected installation.** See the reported and target versions, OS and profile. After generating a token, copy the repair command from that agent’s details.
- **Install Pulse Agent puts the token and command in reach.** Standalone agent management opens the installer for the detected profile and shows uninstall commands for the detected OS.
- **Locked Docker actions open Enable remote commands.** Admins can open it from Update, Start, Stop or Restart, copy the host command and continue when the agent reconnects with commands enabled.
- **Unraid installation checks the boot file before stopping the agent.** If the file needs repair, the installer reports why before stopping the current agent.
- **Pulse detects memory limits in more Linux containers.** Delegated and inherited cgroup mounts can supply the configured cap, including in Proxmox LXCs.
- **Install Help lists server resource needs.** Start with 1 to 2 vCPUs, 1 GiB of RAM and 4 GiB of disk. Keep at least 1.2 GiB free for an in-place upgrade.
- **Update Help explains how to confirm recovery.** It covers persistent container storage and how to verify new polls and fresh agent readings after an update.

## Pulse Pro, AI and hosted

- **Background Patrol proposals stay open for 24 hours.** New and refreshed plans give you more time to review. Pulse checks current conditions and permissions before running a fix.
- **Patrol gives slow summaries more time.** Final responses use the investigation’s timeout for local and OpenAI-compatible providers. Overdue runs are marked timed out.
- **Patrol Inbox can load findings beyond the first 50.** Counts agree with pagination, the weekly digest reflects the active automation mode, and Watch only describes reviewing issues.
- **Assistant and Patrol enforce session and tool permissions.** Access to sessions, finding controls and raw tool output follows current permissions. File, URL and command reads have tighter limits.
- **AI provider keys stay with their saved server.** Changing the server address requires credentials for the new destination. Provider errors and tool results expose less sensitive data.
- **Hosted access follows workspace membership.** Promotions, demotions and removals sync to the workspace. An old sign-in link cannot restore access for a removed member.
- **Patrol and Actions have clearer controls.** Patrol focus and contrast are easier to see. Actions keeps state and source badges together and makes it clear when a refresh is running.
- **Pro Help explains runtime and reporting options.** It covers switching to the Pro runtime, Cloud availability, scheduled reporting requirements and MSP plan limits. The pricing handoff offers a direct link if the redirect stalls.

## Monitoring and service health

- **DNS checks can run from remote agents with Pulse Pro.** Pick an observation location to test its resolver. Results distinguish a failed or wrong answer from a resolver the agent cannot reach.
- **HTTPS checks offer certificate controls.** Pin a fingerprint or explicitly allow an unverified certificate in the editor. A failed test can show the fingerprint the server presented.
- **Availability uses current check settings.** Canceled probes leave no false outage, late results cannot revive paused, edited or deleted checks, and resumed remote checks get a fresh window to report.
- **A Proxmox lock conflict no longer stalls collection.** It could stop VE, PBS and Mail Gateway polls and back up agent reports while the dashboard still answered. Slow expiry cleanup or logging also blocks fewer other reads and reports.
- **Scheduled polls keep their turn.** Earlier work wakes idle workers, slow polls hold one slot and workers survive a poll crash. Retries respect backoff and clear on success. Work from removed connections gives up its place.
- **Scheduler Health shows overdue work and partial reads.** Compare oldest queued polls, retries and recent outcomes by connection, including startup errors. Same-named connections no longer hide each other’s stale polls.
- **Prometheus distinguishes waiting, running and failed polls.** Overdue and retry metrics age between results, retired queues drop out and unfinished planning is timed. Help shows how to alert on missing polls or stalled agent reports.
- **External watchdog status tracks delivery and recovery.** Signals continue when local alerts are blocked. Status distinguishes an old heartbeat from a failed read. Recovery clears queued stall alerts, and changed endpoints get fresh timestamps.
- **The header distinguishes waiting from stalled updates.** Pulse waits for the first snapshot even after connecting. On standalone installs, Updates stalled appears when the server answers but live dashboard updates have stopped.
- **Large inventories use less temporary memory.** Guest and backup polling, PBS matching, Recovery, live broadcasts, agent checks and scheduler scrapes make fewer copies. History trims expired points before growing a full window.
- **Machines and standalone VMs show when agent readings go stale.** Rows, filters and drawers separate reported faults and last-known numbers from current health. Stale readings stop counting as healthy until new reports arrive.
- **History Help explains readings recorded during an outage.** A device can supply chart points from while Pulse was down. Check fresh live readings to confirm collection resumed. Remote-site Help covers connecting to private Proxmox and PBS endpoints.

## Security

- **Proxmox VE 9+ setup skips guest file-read permission by default.** Setup Doctor can remove the old grant. Disabled Linux file commands no longer pause other guest reads. Use ballooning or an existing agent for memory detail.
- **Proxmox and PBS setup protect saved connections.** Discovery respects certificate pins and credential scope. Cluster merges check both endpoints, and Proxmox address changes require credentials for the new destination.
- **Configuration imports respect workspace permissions.** Scoped imports cannot replace protected server credentials or tokens. Imported destinations go through the same checks as saved settings.
- **Monitoring-only agents keep their command limits.** Windows service startup, Docker updates and agent settings enforce the limits. Host, Docker, Kubernetes and Ceph reports stay tied to their owning tokens and workspaces.
- **Remote actions stay on the authorized resource.** Sessions check agent ownership, host and guest actions stay on target, offline linked agents cannot run node commands, and log reads stay within allowed paths.
- **Sensitive requests recheck current access.** Credential rotation ends admin sessions. Actions and settings changes recheck access before applying, and SSH setup requires admin settings access.
- **SSO binds identities and roles to their provider.** Changed group mappings remove old grants. An explicitly unverified OIDC email cannot satisfy an email or domain restriction.
- **Active sessions refresh expired request-protection cookies.** Dashboard reads renew the cookie so an expired one is less likely to block saving settings or performing an action.
- **Large or invalid inputs are bounded.** Limits cover agent reports, alert operations, platform inventories and live requests. Metric history stays scoped to the right resources and workspaces.
- **Notification secrets stay with their saved destinations.** SMTP, Webhook and Apprise validate destination changes. Webhook redirects keep credentials and alert content within the original destination.
- **Installers enforce pinned server certificates throughout downloads.** Least-privilege Linux installs keep the agent executable root-owned and give the service account ownership of its state.
- **Hosted audit records use the authenticated actor.** Pulse takes the actor from the signed-in session and limits oversized entries.

## Other improvements

- **Kubernetes marks stale inventory and records throughout.** Clusters, nodes, workloads, autoscalers, services, networking, storage, configuration, policy and events flag old readings while preserving failures and event severity.
- **Kubernetes Review opens workloads that need attention.** It keeps cluster and namespace filters and includes degraded autoscalers. Workloads adds Kind, and Workloads, Services and Configuration hide empty filtered tables.
- **Kubernetes filters fit each table.** Events, Services, Storage and Configuration show relevant categories. Metadata-only ConfigMaps and Secrets collapse, and event messages have more space.
- **Infrastructure makes connected systems easier to find.** Discovery sits above the searchable list. Coverage includes Docker, Kubernetes and cluster host telemetry. Standalone rows link to Machines, and profiles group by OS.
- **The Proxmox editor puts saved settings first.** Edit the cluster name directly, expand healthy members and setup scripts as needed, and find Pulse Agent options above Save changes.
- **Settings is easier to navigate.** Search recognizes more terms, tabs open at the top, Diagnostics shows readable uptime, and System Logs can filter and wrap lines.
- **Docs has a searchable index and working Help links.** Use the table of contents or Back to Pulse. Direct Markdown links open in the built-in reader.
- **The command palette adds Actions, Docs, themes and kiosk mode.** Cmd/Ctrl+K opens or closes it, G shortcuts still work with type-to-search, and G then C opens Availability. A missing page offers a button back to the workspace.
- **Sign-in preserves your username after a failed attempt.** Failed session checks link to Help, SSO explains when a session could not be confirmed, and Authentication shows how to reveal the hidden local form.
- **SSO setup keeps registration details available.** Copy the saved OIDC callback or a disabled SAML provider’s URLs. Tests flag unreadable SAML certificates, and group mappings preserve punctuation and flag invalid rules or missing OIDC scopes.
- **API Access shows last recorded token use before revocation.** If automatic copy fails, select the token in its reveal dialog. Audit Log shows the event outcome separately from its integrity check.
- **Workspace and role dialogs explain who gets access.** The picker shows the full workspace name, Sharing explains its audience, role deletion explains which grants or denies go away, and declining an invite asks for confirmation.

## Known issues

- **Guest freezes and unexpected Windows guest restarts remain unresolved.** If you stopped monitoring after a guest froze, do not restart it solely to test this release or a beta.
- **Stop Pulse before freeze-enabled backups and confirm polling has stopped.** Before resuming, verify thaw, fresh writes on every backed-up filesystem and normal workload operation, even if the backup reports OK. Monitoring and alerts pause while stopped.
- **Resume only services and timers that were active.** Avoid hooks that ignore a failed stop or resume after a failed or unanswered thaw check. On Kubernetes, confirm persistent Pulse storage and prevent controllers from replacing stopped pods.
- **Guests can freeze without a VM lock.** Replication, cloning a running VM or importing disks can freeze a guest. Reads already in progress can interfere with thaw. Avoid manual guest-agent probes during freeze or thaw.
- **Some Windows guests can still lack Proxmox disk readings.** Use working Machines readings or check in Windows. Keep existing agents and avoid guest restarts or forced probes just to recover the reading.
- **High server memory and out-of-memory stops are still reported.** Stage the rollout if pressure rises or readings stop. Compare LXC memory and swap at similar uptime, workload and limits. Keep readings separate across restarts or counter resets.
- **Use existing logs after a memory stop or host lockup.** Check the Proxmox host kernel and Pulse logs privately. Leave affected agents or Patrol off if paused. Avoid restarts, heap dumps or GPU load changes just to reproduce the problem.
- **Check agent and helper versions after updates.** Use installer maintenance if the helper stayed old. If an older ARMv6 agent offers ARMv7, update manually for ARMv6 and keep its ID and enrollment.
- **Earlier Alert History gaps cannot be recreated.** Keep existing logs and delivery records after a storage failure, even after the history store recovers.
- **TrueNAS CORE can still show blank pool capacity or Disk I/O.** Check capacity in TrueNAS Storage and host Disk I/O in TrueNAS Reporting. Keep the existing API key and permissions.

## Before you upgrade

- Windows Unified Agent binaries are not Authenticode-signed while SignPath remains unavailable and may show an Unknown Publisher warning. Verify downloads with the published checksums and detached signatures.
- Pulse Mobile is being retired on 31 March 2027. It keeps working until then. For alerts on your phone afterwards, add an ntfy, Gotify, or Pushover destination, and open Pulse in your phone's browser. Relay is no longer sold, and existing Relay subscribers now have Pro features at their current price. This candidate does not require a companion mobile release.
- The rollback target is stable `v6.9.0`. On systemd and Proxmox LXC installs, use this command only when `/bin/update` was installed by the Pulse server installer: `sudo /bin/update --version v6.9.0` to return to the previous stable release. For Docker Compose, pin `rcourtman/pulse:6.9.0` and recreate the container.
