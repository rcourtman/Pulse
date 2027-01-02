# Pulse upgrade notes

## Highlights

- **New in Preview: Software updates.** See pending package updates and container image changes in one place, with security updates marked. Serious holes in common software are now found faster than ever, many of them with the help of AI, so knowing which machines are behind matters more than it used to. That is why this page exists. Checks are optional: you turn them on or off for each Debian or Ubuntu machine with one command, and they never install anything. If you also allow remote commands on a machine, you can install its updates from the page, one machine at a time, after you confirm. You can get an alert when security updates are waiting. For now only alpha and beta builds show the page.
- **Patrol can keep machines and containers updated (Pro).** Choose which ones and when. Patrol installs one at a time, checks for 15 minutes that everything still works, and stops and tells you if something broke. **Update now** starts it straight away. It is off until you turn it on. See [the Patrol guide](../AI.md#let-patrol-install-updates).
- A VM no longer sends a memory alert only because Proxmox counts its cached memory as used.
- **New in Preview: Summary.** One page that says what needs you, worst first, then shows each system as a card with its load and what runs on it, plus backups, checks, disk health and the fullest storage. Alpha and beta builds show it at the left of the navigation. The Map is part of the same page: switch from **Cards** to **Map** at the top, and Pulse remembers which you used last. Links to `/map` still work. To open Pulse on Summary, choose **Make this my start page**.

## Breaking changes

**Updating a Linux agent older than v6.11.0 turns its package update checks (APT) off by default.** Other monitoring continues. The upgrade notes say how to turn them back on.

**Some Proxmox VMs stop sending memory alerts.** Without the QEMU guest agent or a Pulse agent, Pulse has only Proxmox's memory reading for a VM, and that reading can count cached memory as used. Pulse no longer alerts on it. Windows VMs keep their alerts if the QEMU guest agent has reported that they run Windows. An alert already open on such a reading closes by itself, usually about 15 minutes after the upgrade.

## Upgrade notes

Open **Alerts > Thresholds > Proxmox** to see which VMs send no memory alerts. To get alerts for them, set up the QEMU guest agent on a Linux VM or install a Pulse agent in it. To keep alerts on Proxmox's reading as before, turn on **Alert on Proxmox's reading** there.

### Package update checks turn off when an older agent updates

This applies if you come to v6.12.0 with Linux agents older than v6.11.0. Those agents checked for pending APT updates automatically. Newer ones wait until you allow it on each machine, so package counts disappear after the agent updates. A missing count means unknown, not zero.

- **To turn checks on or off:** open **Settings > Infrastructure > Package update checks (APT)**, copy the command and run it as root on that machine. Without systemd, set `PULSE_ENABLE_APT_UPDATE_CHECKS=true` or `PULSE_ENABLE_APT_UPDATE_CHECKS=false` in the agent's service environment and restart the agent.
- **What the checks do:** the agent reads local package lists and sends the result to Pulse and any configured observers. The checks install nothing. Where remote commands are on, turning on the checks also lets Pulse install updates that someone confirmed or scheduled. See [the agent guide](https://github.com/rcourtman/Pulse/blob/v6.11.0/docs/UNIFIED_AGENT.md).

### Readings and alerts that may change

Most of these come from corrected readings in v6.12.0, so a change right after the update does not usually mean something new has gone wrong. Pulse does not rewrite stored history, so some charts show a step at the update.

#### Proxmox and backups

- **More backups may show as failed or need attention.** Pulse showed some failed backups as unknown, for example when Proxmox could not get a lock. A guest whose last backup failed could still read **Protected** for up to a week. A backup that Proxmox Backup Server found damaged now says **Verify failed**, not **Unverified**. The problem may be older than the update.
- **Backup and snapshot alerts may start for single VMs and containers.** If you had turned them on for one guest but left the default off, Pulse ignored that setting. It now works, so those alerts will arrive. Check each guest in **Alerts → Thresholds**.
- **A failed push sync job on Proxmox Backup Server now raises an alert.** Pulse did not see these jobs before. If one is already failing, the alert appears after the update and your second copy may be out of date.
- **Pulse no longer calls backups missing when Proxmox hides them from its login.** It says it cannot read their history. This mostly affects read-only tokens. Backups Pulse reads from its own Proxmox Backup Server connection still count.
- **Some Proxmox VMs stop sending memory alerts.** Pulse no longer alerts on a reading that can count cached memory as used. Open **Alerts → Thresholds → Proxmox** to see which VMs, or to keep the old behaviour. The Map no longer marks these VMs **High memory** either.
- **A cluster node in Proxmox maintenance mode stops sending alerts.** Pulse shows it as **Maintenance** and pauses its alerts until Proxmox ends the maintenance. Its VMs and containers still alert.
- **Disk activity may change for VMs that run a Pulse agent.** The reading now comes from the agent, so it includes passed-through disks that Proxmox does not count. If you turned on a Disk I/O alert for such a VM, it now uses this reading. Containers and VMs without an agent are unchanged.
- **Ceph health may appear for the first time.** Pulse could not read some Ceph clusters that run an object gateway or RBD mirror.

#### Storage and disks

- **More storage may be listed under Attention.** The filter now includes storage with an open alert, such as a nearly full pool. Pulse used to list it as healthy.
- **Growth (24h) may change or show a dash.** It showed only part of the change over the day. It now shows all of it, and shows a dash until there is nearly a full day of history.
- **LVM and btrfs storage no longer shows the health of an unrelated ZFS pool.** Storage switched off in Proxmox shows **Disabled**, not **Offline**.
- **Some disks may read a few points fuller.** Pulse left out space that the filesystem holds back, so a disk could show 91% in a table while its alert said 93%. Both now show the higher figure. The alert has not changed.
- **Pulse no longer reads SMART health from NVMe volumes attached over a network.** Check their health on the storage server that provides them. This starts once the agent on that Linux machine has updated.
- **Two kinds of false alert close by themselves.** One said an NVMe drive had no spare capacity left when the drive does not track it. The other stayed open after you removed a machine's last software RAID array. Both close once the agent on that machine has updated.

#### Docker and Kubernetes

- **Docker memory may read higher, and new memory alerts may appear.** On hosts that use cgroup v1, which includes older Linux versions and some NAS systems, Pulse left out shared memory. A container at 89% of its limit could read 1%. The new reading is the correct one, so a new alert means the container really is close to its limit. Raise the limit, or change the threshold in **Alerts → Thresholds**. This starts once the agent on that host has updated.
- **Restart loop alerts may appear for containers that never raised one.** Pulse missed a loop that began after someone restarted the container by hand.
- **Kubernetes may list different pods that need attention.** Failed attempts of a Job that later completed are no longer shown. Once the Kubernetes agent has updated, a pod stuck while being deleted counts too, and stuck pods say why.

#### KVM and Unraid virtual machines

- **Memory use may go blank for VMs found by a Pulse agent.** Many hosts, including Unraid, measure it only when the VM starts, and Pulse kept showing that old figure as current. It now shows only the VM's size once the reading is five minutes old. To see live use, run `virsh dommemstat <vm> --period 10 --live --config` on the host. This starts once the agent on that host has updated.

#### TrueNAS

- **TrueNAS memory, network and disk readings may jump.** On SCALE 23.10 to 24.10, memory read about 100% used, network traffic read 125 times too low and disk activity was empty. On CORE and SCALE 22, network traffic read 8 times too high. Systems with a bridge, bond or VLAN also counted the same traffic twice or more.
- **Read-only datasets no longer show as a problem.** Replication targets are normally read-only. Locked and unmounted datasets are still reported.

#### Alerts, history and Patrol

- **Reminders for an open alert may arrive twice as often.** Pulse skipped every second reminder while alert grouping was on. They now follow the cooldown in **Alerts → Schedule**. The update keeps your setting, which is 5 minutes if you never changed it. Raise it if you want fewer. New installs start at one hour.
- **Proxmox storage that becomes inactive now sends an alert.** Pulse missed it before.
- **Quiet hours may hold more messages.** The **Performance**, **Storage** and **Offline** categories now cover critical alerts of that kind that used to be sent anyway, such as disk temperature.
- **Check that quiet hours are still on.** On some servers they turned themselves off when saved, because the server did not know the browser's name for the time zone, such as `Asia/Calcutta` or `Europe/Kiev`. That no longer happens. If yours are off, turn them on again under **Alerts → Schedule**. The list now has every time zone.
- **Alerts raised while delivery is off are kept.** The ones still open are sent when you turn delivery on again. Pulse used to drop them.
- **Slack mentions now reach people.** `@channel` and `@here` in a Slack webhook showed as plain text. They now notify the channel, also when an alert clears.
- **A webhook that redirects to another path on the same server now shows as failed.** With a 301, 302 or 303 answer the message never arrived, but Pulse counted it as sent. Enter the final address.
- **Renaming a Proxmox connection closes its open alerts and sends them again** under the new name. For a cluster, storage alerts stay open.
- **Deleting something from Pulse closes its alerts with "closed", not "resolved".** The problem may still be there, but Pulse no longer checks it. This covers machines, connections and availability checks.
- **Reminders and escalations now say so.** The heading or email subject starts with "Reminder" or "Escalated" instead of looking like a new alert. Update any filter that matches the start of a subject.
- **Webhooks without a template now include `"event": "alert"` and a `"reason"`,** which is `new`, `reminder` or `escalation`. This matters only if your receiver rejects fields it does not know.
- **Some alerts are worded differently.** For containers, "exited with code 137" replaces "is Exited (137) 4 minutes ago". TrueNAS alerts no longer contain HTML tags. Update any filter or automation that matches the old text.
- **History charts may show gaps.** When storage, a disk or a machine stopped answering, Pulse often stored 0% or repeated the last value. It now leaves a gap. History from before the update keeps the old values until it expires.
- **Patrol may report problems you have not seen before.** Its everyday checks name disks that failed their health test, ZFS pools that are degraded or faulted, and Kubernetes nodes that are not ready. The problem may be older than the update.
- **Machines cloned from one image may now appear separately.** If the image already had the Pulse agent installed, Pulse could show the clones as one machine whose readings switched between them. Clones with different hostnames each get their own row once both have reported again.
- **More machines may be listed under Attention.** On **Machines**, the filter now includes a machine with an open alert that nobody has acknowledged. Pulse used to list it as healthy.
- **Port checks show faster response times.** Earlier times included about 250 ms of Pulse's own waiting.
- **AI usage and cost figures may change.** Gemini's thinking now counts as output, so its figures can rise. For Gemini and OpenAI-compatible services, Pulse now prices cached input separately where it knows the price, so costs can fall. These are estimates, and what your provider charges has not changed.

### What moved in v6.12.0

- **Actions is now inside Alerts.** Open **Alerts → Actions** to review approvals and past results. The Alerts tab counts waiting approvals in blue. Existing `/actions` links still work.
- **The Availability tab appears once you have a check.** Without one, the tab is hidden. Add your first check in **Settings → Availability checks**.
- **Patrol's everyday checks start by themselves.** They use no AI, change nothing and send no notifications. In stable releases you see them once AI is turned on. Beta versions can show them without AI too. They stay off if you had turned Patrol off. Turn them on or off with **Everyday checks** in **Settings → Pulse Intelligence → Patrol**.
- **Hovering a Docker host or container now shows its recent history.** Small charts replace the bars on that row, as on the Proxmox page. To see the bars and their details instead, open **View** above the containers list and set **Row hover** to **Details**. The choice also applies to the Proxmox and vSphere pages.
- **CPU and critical temperature alerts wait five minutes.** Short bursts no longer open an alert. A delay you set yourself still applies.

### Updating safely to v6.12.0

This release makes updates safer, but the version you already run carries out the update to this one. Take a [full backup](https://github.com/rcourtman/Pulse/blob/v6.11.0/docs/MIGRATION.md#full-state-recovery) first.

- **Containers with about 1 GB of memory:** the Community update is now about a fifth of its earlier size, so an update started inside Pulse should finish. On Pulse Pro it can still freeze the container. Follow the [low-memory update steps](https://github.com/rcourtman/Pulse/blob/v6.11.0/docs/AUTO_UPDATE.md#in-app-update-stalls-during-extraction-on-a-low-memory-lxc-or-small-host) instead.
- **Pulse data inside `/opt/pulse`:** do not use **Roll back** while v6.11.0 or earlier is running. It can delete your settings and history. The usual `/etc/pulse` folder is not affected.
- **Slow connections:** a download that takes more than about 5 minutes can fail, which leaves the old version running. This now needs a connection slower than about 0.25 MB per second, or 1 MB per second on Pulse Pro. Update once with the server installer.
- **Docker hosts:** let the Pulse agent update before you update containers from Pulse. The new agent restores most containers that an older agent left half updated. If one is still stopped, start it by hand.
- **Community servers without GitHub access:** the download for one platform now carries only the agent for that platform. If you monitor other platforms, use the complete archive `pulse-v6.12.0.tar.gz` with the server installer from v6.12.0. Older installers refuse that file. It needs about 2 GB of free disk space.
- **Agents that stay on an old version:** run the command from **Agent Doctor** once on that machine. This applies mostly to Windows and to Linux agents that use the privileged helper.

### Sign-in and permission changes in v6.12.0

Most people don't need to do anything. Check these if you use single sign-on, a sign-in proxy, API tokens or automation.

- **Reverse proxy sign-in without the admin role is limited like any other user.** This only applies to Pulse Pro with `PROXY_AUTH_ROLE_HEADER` set. People without the admin role no longer reach user management, audit logs or reports through the proxy. Community already refused them. To give someone that access, add them to the group named in `PROXY_AUTH_ADMIN_ROLE`, or make them an administrator in Pulse if you use its roles.
- **People may get different access at their next single sign-on (OIDC) sign-in, including administrator.** Some providers send a person's groups or email separately from the sign-in token. Pulse did not read them there before, and now it does. A group mapping that never worked can start to give its role, and people Pulse used to turn away may get in. Before you update, open **Settings → Security → Single Sign-On** and check the groups mapped to each role, above all `admin`, and the allowed groups, domains and emails.
- **A browser sign-in lasts 24 hours, or 30 days with Remember me.** This has not changed, and using Pulse does not make it longer. What is new is a limit on the server: a copied sign-in cookie stops working 90 days after you signed in, even if something keeps using it. This includes wall displays and other screens that stay signed in. Agents and API tokens are not affected.
- **An OIDC sign-in now finishes only in the browser that started it.** Most people won't notice. The browser must accept cookies from Pulse. If you open Pulse at a different address than the provider's redirect URL, Pulse first moves you to the redirect URL's address. If a proxy shows Pulse under a path without `/api/oidc/`, start at the redirect URL's address yourself. If the page says the sign-in attempt expired, start again from the Pulse sign-in page.
- **A new address needs its password again.** When you change the address of a TrueNAS or vCenter connection, or the issuer of a single sign-on provider, enter its password, API key or client secret again. Connections you leave alone keep working. Scripts that change an address must send the secret too.
- **API tokens that expire can do less.** They can't change single sign-on providers, and a token they create expires no later than they do. For automation that manages sign-in, use a full-access token without an expiry date. Agents you have already installed keep working.
- **Backup scripts may need a different API token.** A configuration export contains your saved passwords, so a token with only `settings:read` can no longer make one. It gets error 403. If a script exports your configuration, create a token in **Settings → Security → API Access** with both `settings:read` and `settings:write`, and put it in the script. Exports you make in the browser while signed in work as before.
- **Read-only tokens no longer see alert addresses in full.** Webhook addresses and Apprise targets can work like passwords, so a token without `settings:write` now sees them masked. It also no longer sees the audit webhook list. If a script reads either of these, give its token `settings:write` as well.
- **More agent commands ask for approval.** A command that contains `$` outside single quotes now waits for you, even when it only reads. Approve it in **Alerts → Actions**, or write the value out in full.
- **Browser remote access needs a Pulse sign-in.** If you use Cloud Companion to open Pulse in a browser and have never set up a sign-in, set one up before you update.
- **A login set through Docker, Helm or systemd now stays when Pulse reloads its settings.** To remove one, take it out of the place that sets it, and out of Pulse's `.env` if it is there too. Then recreate the container or restart the service.
- **Custom webhook templates have size limits.** Ordinary templates are not affected. If Pulse stops one, the webhook shows a configuration error.

### Proxmox readings and alerts that may change in v6.13.0

Pulse read some Proxmox figures in the wrong unit, or showed a missing value as zero. The corrected readings can raise alerts that were silent before, for problems that may be older than the update.

- **Ceph pools and Mail Gateway may raise alerts for the first time.** This covers Ceph pools that are full or nearly full, and surges of spam or viruses.
- **Some ZFS pools and backup datastores will read fuller.** Space reserved for VM disks now counts as used. A ZFS pool with damaged files now raises an alert.
- **Fewer backups may count as good.** A backup that failed verification no longer does.
- **Missing readings say so.** A node without a CPU reading shows a dash instead of 0%, and a cluster without quorum shows as degraded.

### Proxmox Backup Servers already in Pulse before v6.13.0

- **A server you added with a password before version 6.12 still uses that password.** This is usually the root password. Remove the server from Pulse and add it again to switch to a read-only token.
- **To see sync jobs that use a remote, Pulse needs one more read-only role.** Setup now adds it. For a server that is already in Pulse, run setup again, or run these two commands on the Backup Server. If your token has another name, use that name instead of `pulse-token`.

```bash
proxmox-backup-manager acl update /remote RemoteAudit --auth-id pulse-monitor@pbs
proxmox-backup-manager acl update /remote RemoteAudit --auth-id 'pulse-monitor@pbs!pulse-token'
```

### Webhooks with their own Content-Type in v6.13.0

- **Editing a webhook sets Content-Type back to that service's default.** Pulse hides the saved value, so the form can't show it. If you had set a different one, type it again before you save. Webhooks you don't edit are not affected.

### Sign-in, access and alert changes in v6.13.0

Most people don't need to do anything. Check these if you use single sign-on, organizations, API tokens, your own webhook templates or automation.

- **A username alone no longer brings old roles to single sign-on.** This only matters if you gave someone roles under a plain username in Pulse 5 and they have not used single sign-on since. They sign in without those roles, and the log names the username. Give them their roles again in the user settings. Roles saved under an email address still move.
- **A new address for a Proxmox cluster starts with a fresh member list.** When you change the address of a cluster connection, Pulse finds the members again from the new address. Set any custom member addresses and web links again. Names you chose are kept.
- **Sign-in limits from Pulse 5 are carried over.** This only matters if you set `OIDC_ALLOWED_GROUPS`, `OIDC_ALLOWED_DOMAINS` or `OIDC_ALLOWED_EMAILS` for Pulse 5. If you already moved to Pulse 6, they apply once after this update, unless someone has changed the provider's limits since. If a person can't sign in after the update, check those settings and the limits in **Settings → Security → Single Sign-On**.
- **`BACKEND_HOST` from Pulse 5 is carried over when you upgrade from Pulse 5.** Pulse keeps listening on that address. A server already on Pulse 6 still ignores it, and now logs a warning. To choose the address there, set `BIND_ADDRESS`.
- **Patrol and the Assistant ask for approval before more commands.** Approve them in **Alerts → Actions**.
- **Only administrators can join or split machines that Pulse shows as one.** Other people see an error if they choose **Split merged resource**.
- **API tokens that expire can't change user roles.** For automation that manages users, use a full-access token without an expiry date. Agents you have already installed keep working.
- **A reinstalled agent can't take over a connection that goes through another agent.** If a Proxmox connection reaches its server through an agent, and you install a new agent there, remove the old connection first. If Pulse can no longer reach the saved address, remove the connection or choose the agent in its settings. Connections that Pulse reaches directly are not affected.
- **Some Ollama models now get filtered requests.** If your Ollama server has a public address, or the model runs in Ollama's cloud, Pulse removes passwords, tokens and restricted names before it sends a request. Ollama at a private address or a local name (such as `.lan` or `.local`) is not affected. A server you reach by a public-style domain name is filtered, even on your own network.
- **Organizations: save your availability checks once.** This only matters if you use organizations. A check that an organization owner or admin saves now follows the organization's address limits each time it runs, and connects without a web proxy. Checks that an instance administrator saves are not affected.
- **Webhook templates that use `{{.AlertURL}}` or `{{.Instance}}` need Pulse's public URL.** Both are empty until you set it.
- **Slack no longer shows link previews in Pulse's alerts.** The links still work.
- **Open logs and update progress stop when someone loses access,** for example after a password change or when they stop being an administrator. Sign in again to carry on.
- **Scripts that read network scan results from the live connection need a change.** The live message now says only that a scan has finished. Read the results from `/api/discover` as an administrator.
- **Pulse refuses a new type of SSH key from a machine it already knows.** This only matters if Pulse reads temperatures over SSH and you change that machine's SSH keys. Remove its old line from `~/.ssh/known_hosts_sensors` in the home folder of the account that runs Pulse. Pulse saves the new key the next time it connects.
- **The server installer stops if the `bin` folder in Pulse's install folder is a link.** Pulse keeps running. Replace the link with a regular folder, then run the installer again.
- **A Docker host or Kubernetes cluster stays with its own agent when Pulse restarts.** Most people won't notice. If you gave an agent another API token by hand and it now appears twice, revoke the old token in **Settings → Security → API Access**. A reinstall with the command from Pulse needs nothing.
- **Patrol leaves more alerts for Pulse to close.** Patrol now closes an alert only when Pulse's own reading shows that the problem is over. Other alerts close as usual when their check passes.
- **Hosted organizations: deleting one needs a signed-in person.** An API token can no longer schedule the deletion.
- **Charts cover up to 10,000 new containers a day on each Docker host.** Only hosts that create very many short-lived containers reach this.
- **A Docker host that is gone for good can be removed from its offline alert.** Choose **More → Remove host** there.

### New installs start with one question in v6.13.0

- **Only alpha and beta builds do this for now.** A new install asks what Pulse should look after first, and pages appear once there is something to put in them. Stable builds start as before.
- **An install you already use does not change.** It keeps every page after the update, also on alpha and beta builds.

### Changed settings requests in v6.13.0

This matters only if a script or an AI changes settings through the Pulse API. The web pages work as before.

- **`PUT /api/alerts/config` keeps the thresholds you leave out.** Sending only the CPU threshold used to remove the memory and disk ones. To remove a threshold now, send `null` for it.
- **A misspelled setting name returns `400` and saves nothing**, there and in `POST /api/system/settings/update`. Pulse used to report success and ignore it.

If a script has changed single thresholds before, open **Alerts → Thresholds** and check that the others are still there.

### Smaller Pulse Pro downloads in v6.13.0

This applies to Pulse Pro on Linux and in Proxmox containers. Docker images still include every agent.

- **The Pulse Pro download is about a fifth of its earlier size.** It now carries only the agent for the server's own platform, as the Community download has since v6.12.0. An update started inside Pulse should now finish in a container with about 1 GB of memory. Pulse gets agents for other platforms from GitHub when they are needed.
- **Servers that can't reach GitHub need one more step.** If you monitor other platforms, update Pulse Pro as usual, then add the other agents from the complete archive `pulse-v6.13.0.tar.gz` on the public release page. Follow [these steps](https://github.com/rcourtman/Pulse/blob/v6.12.0/docs/UNIFIED_AGENT.md#agents-on-a-different-platform-from-the-pulse-server), and repeat them after each server update. Do not install Pulse from that archive, because it holds the Community server.

### Connections and agents in v6.13.0

- **Some Windows agents will start accepting commands.** This only matters if you turned on **Allow Pulse to run commands on this host**, or used `-EnableCommands`, when you installed the agent. The Windows service ignored that choice, so commands usually stayed off. Once they update, Pulse can run commands on those machines, as you chose. Agents installed for monitoring only don't change. To keep an agent to monitoring, open PowerShell as Administrator on that machine and run `$env:PULSE_ENABLE_COMMANDS = "false"`. Then, in the same window, run its update command from **Settings → Infrastructure → Agent Doctor**.
- **TrueNAS connections without HTTPS now show a warning.** They keep working. Pulse may send their API key or password unencrypted, so turn on **Use HTTPS** if your TrueNAS supports it.
- **Agents behind a reverse proxy are limited by their own address.** This applies if the proxy is listed in `PULSE_TRUSTED_PROXY_CIDRS`. Before, all agents behind one proxy shared a single limit on command connections.
- **Organizations: Proxmox and email connections follow the organization's address limits.** This only matters if you use organizations. It applies when an organization owner or admin adds a connection, changes its address or imports a backup, when a setup script or agent registers a connection for the organization, and when a connection stops going through an agent. Those connections no longer use a web proxy. If one can be reached only through a proxy, ask an instance administrator to save it. These connections also need the Pulse agent to show temperatures, because Pulse no longer reads them over SSH. Connections you already have keep working.

### Hosting Pulse for your clients in v6.13.0

- **Update your control plane to v6.13.0 soon.** This only matters if you run Pulse for clients on your own server. The update includes a security fix for how team member changes reach client workspaces. Follow [Upgrading to a new release](https://github.com/rcourtman/Pulse/blob/v6.12.0/docs/MSP.md#upgrading-to-a-new-release). For this fix, updating the control plane is enough, and client workspaces keep running.
- **Only the person who runs the service can suspend an organization or lift a suspension.** This only matters if you host Pulse for other organizations. Organization owners and API tokens can no longer do either, and owners can't delete an organization while it is suspended. If a script uses a token for this, have it sign in with the administrator's user name and password. Open live pages of a suspended organization now stop updating within about 15 seconds.
- **Check for existing suspensions before you update client workspaces.** An owner who suspended their own organization can't lift that any more. First run `upgrade.sh` without `--rollout-tenants`. Then run the new `suspension list` command, and lift any suspension you don't want to keep with `suspension lift`. After that, run `upgrade.sh --rollout-tenants`. `docs/MSP.md` in this release lists the commands.

### Reports in v6.13.0 (Pro)

- **Peaks in reports over several days may be higher.** They came from hourly or daily averages, so a short spike did not show. They now show the highest and lowest readings.
- **Reports may list more alerts.** An alert that fired and cleared during the period was left out unless it cleared just before the report was made. Alerts that started after the period no longer appear.
- **Availability for a past month no longer depends on what happened after it.** A machine that stopped in July could show as down for all of June.
- **A metric with no data shows a dash, not 0%.**
- **Scheduled reports print times in the schedule's time zone**, and every PDF names the zone it uses.
- **A scheduled report missed by more than a day now shows as Failed.** Choose **Retry** to make it. A schedule also says when it left out a machine that Pulse no longer has.
- **After a restart, Pulse waits three minutes before it makes a report that was due**, so machines have time to reconnect.

### Alerts that may start in v6.13.0

- **A worn SSD on a Proxmox node may raise an alert.** This happens where disk monitoring is switched off for that Proxmox connection and a Pulse agent runs on the node. Pulse already showed the disk as critical but sent no alert. The disk may have been worn for a long time.
