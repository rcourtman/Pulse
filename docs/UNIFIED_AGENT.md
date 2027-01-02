# Pulse Unified Agent

The unified agent (`pulse-agent`) is the single host-installed Pulse infrastructure agent binary. It combines host, Docker/Podman, Kubernetes, Proxmox-local, and other enabled node-local telemetry modules into one deployment and one service.
Install it on standalone hosts and on machines where Pulse needs full node-local telemetry.
For API-backed platforms, start with the platform connection first and add the agent only where local telemetry is needed.

For remote Proxmox sites, keep PVE and PBS APIs off the public internet and
choose one of two connection models:

- **Direct API over LAN or VPN (preferred when reachable):** Pulse polls the
  PVE or PBS API directly for platform data such as guest inventory or backup
  history. A host-only agent without `--enable-proxmox` and `proxyAgentId`
  sends only host-local readings. A connected agent does not mean Pulse can
  reach the APIs directly.
- **Zero-VPN read-only outbound agent proxy (NAT or hosted Pulse Cloud):** When
  Pulse cannot reach PVE or PBS directly over a LAN or VPN, a monitoring-only
  agent installed on the PVE or PBS host with `--enable-proxmox` (and
  `--proxmox-type pve` or `--proxmox-type pbs`, or auto-detected) can bind
  `proxyAgentId` on the node and proxy strictly read-only `GET /api2/json/...`
  API queries over `/api/agent/proxmox-proxy/ws`. This does not require
  `--enable-commands`, `agent:exec`, inbound firewall ports, or a VPN. See
  [Read-Only Outbound Proxmox and PBS API Proxy](AGENT_SECURITY.md#read-only-outbound-proxmox-and-pbs-api-proxy)
  for token scope, local TLS pinning, and split-port routing.

For Proxmox, install the agent only where you need telemetry that the Proxmox
API cannot provide, such as host SMART and temperature data, local
ZFS/Ceph/mdadm detail, arbitrary host mount reads, or the full mounted
filesystem breakdown for running LXCs. Docker containers inside LXCs can be
reported by a Proxmox host agent when the server has explicitly enabled the
privacy-bounded LXC inventory mode; Docker/Podman inside VMs still needs a
guest-local agent or another explicit guest reporting path.
Basic Proxmox inventory and utilization can use a read-only or narrowly scoped
Proxmox API token instead. Settings uses that API inventory path as the
default for new PVE/PBS setup. See [Agent Security](AGENT_SECURITY.md) for
the root-service trade-off, restricted-user expectations, and supply-chain
verification guidance.

> Note: For agent-based temperature monitoring, use `pulse-agent --enable-proxmox` or SSH-based collection. The legacy sensor proxy has been removed. See `docs/TEMPERATURE_MONITORING.md`.

When each Proxmox cluster node runs an agent, add
`--disable-cluster-peer-sensors` (or set
`PULSE_DISABLE_CLUSTER_PEER_SENSORS=true`) to keep temperature collection local
to each node. This preserves local host telemetry and Proxmox integration while
preventing duplicate root-SSH sensor polling between cluster peers.

## Quick Start

Choose the host profile and create a monitoring token in the UI:
**Settings → Infrastructure → Install on a host**

Choose a target profile in that screen when you want explicit install flags for Docker, Kubernetes, Proxmox VE, or Proxmox Backup Server.

Keep the token out of shell commands, history, URLs and screenshots. Use the
private-file installation steps below; the command arguments contain only the
file's path. A Pulse agent token is not a Proxmox or PBS API token. Monitoring
does not require command execution: leave that option off unless you intend
to grant it. See [Agent Security](AGENT_SECURITY.md) before choosing a root
host agent instead of an API connection or the opt-in Linux safe profile.

For a Proxmox VE cluster, one API connection already provides cluster-wide
inventory; the agent is per host. Repeat the private-file installation on each
cluster node where you want agent-provided telemetry (temperatures, SMART, host
identity), using the intended profile. Each agent registers itself and attaches
to its own cluster member.

The same installer is also the supported v5-to-v6 agent upgrade path.
Run it on the host that already has the v5 `pulse-agent` service to replace the
binary and service configuration in place; do not uninstall the old service
first unless you are intentionally removing that host from Pulse.

### Moving Pulse to a new address

Configuration export/import restores API-token records, not the server-side
agent inventory, enrolment state, profiles or assignments. See the
[configuration-transfer scope](MIGRATION.md#configuration-transfer) before
retiring the old server. Import cannot rewrite the primary Pulse URL on remote
machines because agents initiate the connection. Prefer a stable DNS name for
the primary URL, but still verify fresh reports and agent admission after a move.

After importing the configuration on a Pulse server with a different address,
retarget each existing standard Linux agent from that agent machine. Download
and inspect the installer from the **new** Pulse address using the HTTPS
preparation below; retargeting reuses the saved credential, so do not create
another token just for this operation:

```bash
bash "$HOME/.config/pulse/agent-install.sh" \
  --retarget --url https://pulse.example.com
```

The retarget operation recovers the existing token, agent ID, enabled
collectors, and other service options. It does not carry the old endpoint's
TLS bypass, custom CA, or certificate fingerprint to the new address. Supply
`--cacert` or an independently verified `--server-fingerprint` explicitly
when the new agent endpoint requires it. The installer download itself must
use a trusted certificate or a separately verified CA file; an agent
fingerprint option does not verify that earlier download. The script must
come from the new server so it supports retargeting. If retargeting is not
supported on that host, use the private-file installation below with the
intended profile, rather than uninstalling the existing service first.

On Windows, use the PowerShell private-file installation below from the new
Pulse server as Administrator, including the desired collector options.
Do not expect the configuration import itself to make agent-only machines
appear at the new address.

An installed agent has one **primary** Pulse URL and token. The primary is the
only server allowed to supply remote configuration, commands, enrollment, or
updates. The same collection can also be sent to explicitly configured,
report-only **observer** instances; see [Observer destinations](#observer-destinations).
After an upgrade, check the relevant platform page or **Machines** view once
the agent has reported, and confirm the host-local version with
`pulse-agent --version` if the UI has not received a fresh report yet. On
**Machines**, **Last seen** for a Pulse Agent machine does not tell you when
readings were collected: after an outage, a recent time can reflect a queued
report rather than fresh collection.

This is the agent installer served by your Pulse server. It is separate from the
top-level GitHub `install.sh`, which installs or updates the Pulse server itself.

### Private-file installation: Linux, macOS and NAS

Use an administrative shell **on the host being monitored**, not the Pulse
server or an unrelated container. Linux/systemd, macOS, Synology and TrueNAS
use the same preparation. TrueNAS SCALE uses systemd; CORE uses rc.d. An API
connection is usually enough for TrueNAS inventory and usage; an agent is
optional for host-local data.

1. In that shell, protect the file before opening the editor. Save only the
   Pulse agent token, with no quotes or header. This preparation preserves an
   existing regular token file and refuses symlinked or non-regular credential
   paths. **Stop if preparation fails**; do not continue to the installer:

   ```bash
   (
     set -eu
     umask 077
     config_dir="$HOME/.config/pulse"
     credential_file="$config_dir/agent-token"
     if [ -L "$HOME/.config" ] || [ -L "$config_dir" ] || [ -L "$credential_file" ]; then
       printf 'Refusing a symlinked credential path.\n' >&2
       exit 1
     fi
     if [ -e "$credential_file" ] && [ ! -f "$credential_file" ]; then
       printf 'Credential file must be a regular file.\n' >&2
       exit 1
     fi
     mkdir -p "$config_dir"
     chmod 700 "$config_dir"
     touch "$credential_file"
     chmod 600 "$credential_file"
     vi "$credential_file"
   )
   ```

   This is a plain token file, **not a shell script or `.env` file**. Do not
   include `PULSE_TOKEN=`, `export`, comments or surrounding quotes. For an
   existing authentication failure, use the [token-file format guidance](#token-file-format-is-not-shell-syntax)
   before changing the saved credential or running another installation.

   Before a first installation, check the complete value privately against the
   token just generated, not only its visible ends. Current **Infrastructure →
   Install on a host** tokens contain exactly **64 lowercase hexadecimal
   characters** (`0–9`, `a–f`); duplicated characters or an internal space or
   newline are not part of that value. This describes that generator, not every
   legacy, manually supplied or bootstrap credential. A matching shape alone
   does not authenticate a token. Keep the value out of commands, terminal
   output, screenshots and reports.

2. Replace `https://pulse.example.com` with your Pulse server's HTTPS address
   in both the download and installation commands. Download to a new private
   file. This ignores local curl settings, accepts only HTTP **200** over HTTPS,
   and does not follow redirects or overwrite an existing installer:

   ```bash
   (
     set -eu
     umask 077
     config_dir="$HOME/.config/pulse"
     installer_file="$config_dir/agent-install.sh"
     if [ -L "$HOME/.config" ] || [ -L "$config_dir" ] || [ ! -d "$config_dir" ]; then
       printf 'Prepare the private token directory first.\n' >&2
       exit 1
     fi
     if [ -e "$installer_file" ] || [ -L "$installer_file" ]; then
       printf 'Refusing to replace an existing installer path.\n' >&2
       exit 1
     fi
     chmod 700 "$config_dir"
     download_file=$(mktemp "$config_dir/agent-download.XXXXXX")
     curl_exit=0
     status=$(curl --disable --fail --silent --show-error --proto '=https' \
       --connect-timeout 10 --max-time 60 --output "$download_file" \
       --write-out '%{http_code}' https://pulse.example.com/install.sh) || curl_exit=$?
     printf 'HTTP %s\n' "$status"
     [ "$curl_exit" -eq 0 ] || exit "$curl_exit"
     [ "$status" = 200 ]
     mv -n "$download_file" "$installer_file"
     [ ! -e "$download_file" ]
   )
   ```

   **Stop if the download fails.** A temporary download, redirect or TLS error
   is not an installer; do not execute its temporary file. Inspect the saved
   `agent-install.sh` only after a successful download. If that path already
   exists, review it locally rather than deleting or overwriting it blindly;
   retargeting needs the installer from the **new** server, not an older saved
   copy. Preserve any earlier copy separately through normal maintenance
   before downloading again.

   Keep `--disable` first in the curl command: local settings could enable
   tracing, redirects or a TLS bypass. Do not bypass certificate verification
   or pipe an unchecked response into a privileged shell. For a private CA,
   add curl's `--cacert` **after `--disable`**, using a separately verified CA
   file, and supply the installer's `--cacert` option for the agent connection
   as well. A successful download is not signature verification; inspect and
   trust the serving Pulse installation before executing its script. Do not
   substitute GitHub's top-level `install.sh`: that installs the Pulse server,
   not the agent.

3. Install with the private token file, adding a profile from
   [Installation Options](#installation-options) when needed:

   ```bash
   bash "$HOME/.config/pulse/agent-install.sh" \
     --url https://pulse.example.com \
     --token-file "$HOME/.config/pulse/agent-token"
   ```

Keep the bootstrap token file private and remove that copy when no longer
needed; do not delete the installed agent's runtime credential. Check a fresh
report in Pulse and `pulse-agent --version` on the host. A started service or
hardware capacity alone does not prove that every requested metric is present.

### Windows (PowerShell, run as Administrator)

Use a **new** setup directory under your own Windows profile; if it already
exists, choose another name. The following preparation grants access only to
your account and SYSTEM. Stop if directory creation or the ACL command fails:

```powershell
$setupDir = Join-Path $env:USERPROFILE 'PulseAgentSetup'
New-Item -ItemType Directory -Path $setupDir -ErrorAction Stop | Out-Null
$userSid = [Security.Principal.WindowsIdentity]::GetCurrent().User.Value
icacls.exe $setupDir /inheritance:r /grant:r "*${userSid}:(OI)(CI)F" '*S-1-5-18:(OI)(CI)F'
if ($LASTEXITCODE -ne 0) { throw 'Could not protect the setup directory' }
$tokenFile = Join-Path $setupDir 'agent-token.txt'
New-Item -ItemType File -Path $tokenFile -ErrorAction Stop | Out-Null
Start-Process -FilePath notepad.exe -ArgumentList "`"$tokenFile`"" -Wait
```

In Notepad, save only the Pulse agent token, with no quotes or header. Never
paste it into a PowerShell command or assign a literal secret to an environment
variable. Replace the example HTTPS address in both commands below. Download
and inspect the script first; do not use `Invoke-Expression` on a web response:

```powershell
$installerFile = Join-Path $setupDir 'install.ps1'
Invoke-WebRequest -UseBasicParsing -Uri 'https://pulse.example.com/install.ps1' -OutFile $installerFile -ErrorAction Stop
```

Only after a successful download and inspection, run the saved script. Windows
blocks script files by default, so the first line allows them in this window
only. Clear an old `PULSE_TOKEN` environment value so it cannot override the
file:

```powershell
Set-ExecutionPolicy -Scope Process -ExecutionPolicy Bypass -Force
Remove-Item Env:PULSE_TOKEN -ErrorAction SilentlyContinue
& $installerFile -Url 'https://pulse.example.com' -TokenFile $tokenFile
```

To monitor Docker as well, add `-EnableDocker $true -EnableHost $true`. With
`-EnableDocker $true` alone, the installer turns the Windows host's own metrics
off.

Other options include `-EnableKubernetes $true`, `-Interval`, `-Hostname`,
`-AgentId`, `-CACertPath`, `-ServerFingerprint` and `-ObserversFile`.

Keep the setup directory private and remove the bootstrap copy when no longer
needed, not the installed service's token. Verify a fresh report and the
installed agent version; the remaining platform trust trade-offs are in
[Agent Security](AGENT_SECURITY.md).

## Features

- **Host Metrics**: CPU, memory, disk, network I/O, temperatures
- **Docker Monitoring**: Container metrics, health checks, Swarm support (when enabled)
- **Kubernetes Monitoring**: Cluster, node, pod, and deployment health (when enabled)
- **Libvirt/KVM Monitoring**: Read-only VM inventory, state, vCPU, memory, and disk/network rates when the Linux host exposes `virsh`
- **XCP-ng Monitoring**: Read-only pool and VM inventory, power state, vCPU, and memory when an XCP-ng control domain exposes `xe`
- **External Probes** (Pro): runs availability checks assigned to this agent from the Pulse server and reports the results back — see below
- **Auto-Update**: Automatically updates when a new version is released
- **Multi-Platform**: Linux, macOS, Windows support

Host reports also carry bounded passive network and hardware metadata when the
underlying platform exposes it. On Linux, the host module reads IPv4 default
gateways from `/proc/net/route` (up to `8`, lowest metric first, skipping
point-to-point routes without a gateway) and DNS servers from `/etc/resolv.conf`
(falling back to `/run/systemd/resolve/resolv.conf` when `/etc/resolv.conf`
lists only loopback `systemd-resolved` stubs, up to `8` servers), omitting the
field on platforms where neither file is present. On Linux, it also passively
reads established TCP socket endpoints from `/proc/net/tcp` and
`/proc/net/tcp6` (capped at `128` unique internal peer pairs per snapshot),
keeping only private RFC 1918, IPv6 ULA (`fc00::/7`), and RFC 6598 CGNAT or
overlay (`100.64.0.0/10`) peers and discarding public internet, loopback,
link-local, multicast, and self-IP sockets on the host before transmission.
When Docker monitoring is enabled, container reports include detected hardware
accelerator classes (`GPU`, `AMD GPU`, `iGPU`, `TPU`, `NPU`) from container
device requests, runtime settings, and device mappings (`/dev/nvidia*`,
`/dev/kfd*`, `/dev/dri*`, `/dev/apex*`, `/dev/hailo*`), bounded on the server
to at most `8` labels of up to `24` characters each. Proxmox VE VM `hostpci*`
and LXC device passthrough entries are parsed on the server from cached guest
configurations with no extra Proxmox API requests.

The opt-in Linux typed-helper collector profile keeps auto-update enabled
without making its root-owned binary writable by the service account. The
collector downloads and self-tests the signed artifact in a fixed
collector-owned quarantine; the no-network helper revalidates it, promotes it
to root-only staging, atomically activates it, and owns identity-bound rollback
if restart fails. There is no fallback to direct unprivileged replacement.
The profile is opt-in, not the installer default.
See [Agent Security](AGENT_SECURITY.md#least-privilege-agent-profile).

On Linux systemd, the safe monitoring profile and remediation lifecycle are
separate install choices. `--least-privilege --enable-privileged-helper`
selects the opt-in unprivileged collector and no-network helper. Adding
`--enable-action-runner --action-token-file <private-file>` installs the
root-owned runner with a separately issued, host-bound action credential.
The runner verifies HTTPS using the host's system trust store, an explicit
`--cacert` file, or a separately verified `--server-fingerprint`. A collector's
saved `--insecure` setting does not disable runner verification or prevent
enrollment once the host trusts the server certificate. Adding the internal CA
to the host trust store also lets subsequent runner updates use normal trust.
`--disable-action-runner` and `--uninstall-action-runner` remove remediation
without removing the collector. The runner accepts only the documented typed
host, Proxmox guest, and container operations; shell, generic exec,
unrestricted file reads, and deploy requests remain forbidden.

**Local permission for APT checks.** Older Linux agents checked for pending
packages automatically. After upgrading the agent, checks are off until you
opt in on that machine. A missing report means Pulse has no agent count.
Independent Proxmox checks can still report updates.

In **Settings > Infrastructure**, open **Package update checks (APT)**
to see the last reported status by agent. Choose **How to turn checks on**
or **How to turn checks off** and copy the command to run as root on that
machine. It saves your choice in
`/etc/systemd/system/pulse-agent.service.d/zz-pulse-apt-checks.conf` and
restarts the agent. Opening the guide does not change the agent’s permissions.

**On a Proxmox node, this can reach into containers.** If the agent on the node also
has remote commands on, turning checks on makes it run the same check inside every running
Debian, Devuan and Ubuntu LXC container on that node, about every 30 minutes, through
`pct exec`. The check reads and changes nothing, but you can't leave out single
containers. With remote commands off, the agent checks only the node itself.
The agent also has to run as a systemd service named exactly `pulse-agent.service`,
because Pulse binds the commands it runs to that service. Under any other name it
leaves the containers out, and **Software updates** says so on each one.

Set `PULSE_ENABLE_APT_UPDATE_CHECKS=true` in the collector service environment
or pass `--enable-apt-update-checks` directly to the agent. To edit systemd yourself, use
`systemctl edit pulse-agent.service` to add the following override.

```ini
[Service]
Environment=PULSE_ENABLE_APT_UPDATE_CHECKS=true
```

Without systemd, put the same variable in `/etc/default/pulse-agent`. On OpenRC,
put `export PULSE_ENABLE_APT_UPDATE_CHECKS=true` in `/etc/conf.d/pulse-agent`.

Restart the agent to apply the change. To revoke permission, change the value
to `false` and restart again. An explicit denial in either setting takes
precedence. With checks off the agent also removes package results from
queued reports before retrying delivery. Previously delivered reports are
unaffected. Remote profiles and command access cannot grant this permission.

Before applying or rolling back the safe service profile, remove the APT
override, including that file. Profile changes require a service without drop-ins. Restore the
override and restart the agent afterwards if you still want the checks.

Read-only Linux APT pending-update inspection runs directly in the collector
without requiring an action runner or package-remediation authority.
Once you opt in, the first host report starts a check. The agent reuses each result for 30
minutes while running. Reports to Pulse and any configured observers include
the update count, an inventory fingerprint, names and versions for up to 200
pending packages, check time, error status and any restart requirement.
This check uses existing local package lists. It neither refreshes indexes
nor installs packages. APT needs something else to refresh them regularly, such as
`unattended-upgrades`. When the lists are over 2 days old or their age is
unknown, Pulse still shows the updates it found, and does not report that none are
waiting. It resolves `apt-get` from its fixed trusted catalog and runs only
`apt-get -s -o Debug::NoLocking=1 -o Dir::Bin::ischroot=/bin/false upgrade` in a clean environment (`LC_ALL=C`)
with a 20-second deadline and process-group cancellation, failing closed on
truncated or cancelled output rather than reporting zero pending updates.

On an agent that is also allowed to run commands, this permission lets Pulse
install the waiting updates after an admin confirms them, or on a
[schedule](AI.md#let-patrol-install-updates) you set for that machine. To install
by hand, open **Software updates**, expand the machine and choose **Install
updates**. It covers one machine at a time and does not need Pulse Pro.
Afterwards Pulse checks that the packages are installed, not that your services still work. The agent
must run as its systemd service. Pulse does not install updates on machines that
run Proxmox itself. Update those in Proxmox. On a Proxmox node both permissions together also
cover the running Debian, Devuan and Ubuntu LXC containers, which the agent
checks and updates from outside. Without permission to run commands it only
reports. See [what runs and who decides](AGENT_SECURITY.md#package-updates-on-a-command-enabled-collector).

Agent Doctor shows the reported collector service user, command-authority
ceiling, collector credential scope, and typed-helper configuration separately
from the tenant- and host-bound action-runner credential and connected-session
state. It does not treat a healthy collector as proof that actions are ready.
For an eligible Linux systemd host, enrollment returns one credential reveal
kept only in the open page's memory. Start the generated `/dev/tty` prompt,
copy and paste the secret into that prompt to write the private root-owned
token file, and then run the installer command, which carries only
`--action-token-file <private-file>` in its arguments. Re-enrollment atomically
replaces the prior credential for the same tenant and canonical agent ID; a
failed persistence write retains the previous credential, while a successful
rotation invalidates it.

Use `--safe-profile-inspect` to report the current profile and calculated
differences without changing the host. `--safe-profile-apply` performs the
explicit collector/helper migration and retains a rollback snapshot;
`--safe-profile-rollback` restores it. These commands are proven only for
Linux systemd and fail closed elsewhere. Appliance, non-systemd, Windows, and
macOS installs remain explicit legacy/full-trust profiles until their own
runtime and migration boundaries are qualified.
Inspection includes unit identity/groups, ambient capabilities, binary
ownership/mode, provider flags, helper/command state, independent runner
presence, and the expected telemetry/action degradation. Apply preserves the
collector token and agent identity, commits only after local health, helper
socket, and server registration checks, and restores the exact prior
collector/helper profile on failure. It never changes a separately installed
runner, and ordinary `--update` never implies a profile migration. The secure
runtime separation remains a proposed hardening lane; the product-wide default
does not change until representative real Linux hosts pass migration,
activation, rollback, provider-parity, and action-session qualification.

On Linux, the host module automatically checks for `virsh`. When the agent can
open the default libvirt connection read-only, defined domains appear as VM
workloads under that host. Collection uses libvirt's bounded bulk statistics
interface and does not grant Pulse VM start, stop, console, or configuration
authority. If `virsh` is absent, the socket is inaccessible, or the driver does
not support the requested statistics, normal host reporting continues without
libvirt inventory.

Pulse shows a VM's memory use only from a recent reading by the guest itself,
through its virtio balloon driver. Unraid and many other KVM hosts take that
reading once, when the VM starts, so Pulse shows the VM's memory size and leaves
its use blank after five minutes. To see live use, turn on balloon statistics for
the VM, for example with `virsh dommemstat <vm> --period 10 --live --config`.

Appliance packaging can still differ. In particular, a QNAP installation must
make its Container Station libvirt client/socket available to the agent service;
the presence of KVM processes alone is not enough to establish a readable
libvirt connection.

On XCP-ng, the host module automatically checks for the local `xe` CLI. It
uses only bounded `pool-list`, `host-list`, and `vm-list` queries: no XAPI
credentials or VM lifecycle authority are added. The XCP-ng pool becomes the
host's cluster grouping, and pool-wide VMs are de-duplicated by UUID and
parented to the resident Pulse host when that node also reports. If several
pool nodes run the Unified Agent, their identical pool views coalesce rather
than creating duplicate workloads. A failed `xe` query preserves the last
successful inventory while normal host metrics continue to report.

This local integration covers one XCP-ng pool. Multi-pool deployments that
need a central Xen Orchestra connection remain a separate integration surface.

### Name a machine in Pulse

From `v6.12.0`, to show a clearer name than the hostname, open the machine on **Machines**, go
to **Manage → Access → Show access**, enter a **Name** and select **Save**. You
do not need to change anything on the machine itself. **Use hostname** removes
the name.

The name is used on the **Machines** page only: in the list, its sorting and
search, and the title of the machine's details. The reported hostname stays
beside that title, and searching for it still finds the machine. The agent's
identity, Proxmox and Docker matching, alerts and history keep using the
reported hostname and ID, so naming a machine does not create a second entry or
lose history. Changing `--hostname` instead changes what the agent reports.

### Viewing standalone VMs and stale host telemetry

Virtual machines reported by standalone Pulse Agents (Unraid, Linux libvirt/KVM,
and XCP-ng) appear automatically under **Machines → VMs** (`/standalone/vms`).
Select a host's VM count cue on **Machines** to open `/standalone/vms?host=<id>`
scoped to that host, or search by guest name with `/standalone/vms?q=<name>`.

When a standalone host agent stops reporting on time, Pulse qualifies the cached
readings rather than presenting them as live:

- On **Machines**, an inline warning banner above the table reports
  `Telemetry is stale for <host>. CPU, memory, disk, and sensor readings shown are last known values until their agents report again.`
  (naming up to three stale hosts, longest silence first, with `+<N> more` for
  additional hosts), and affected hosts appear under **Attention** with an
  inline `Stale · <age>` cue (`Stale data` when no valid post-2000 report time
  or reported age is known, compact `Stale`) and drawer notice
  (`Agent has stopped reporting.` with `Last report <age>. Showing last known readings.`
  and `Last error:` when recorded) until the agent reports again. A host enters
  this state when backend health or the agent source marks it stale or
  impaired, or when its last report exceeds 5 minutes. When the agent source
  reports an explicit `error`, `failed`, or `unauthorized` status (or an error
  before a status is established on a non-stale host), Machines separates it
  from quiet staleness with a dedicated banner
  (`Agent collection failed for <host> (<age>). CPU, memory, disk, and sensor readings shown are last known values until collection recovers.`),
  an amber **Collection error** indicator and inline `Collection error · <age>`
  (or `Collection error`) cue on desktop and phones, an `(error)` marker in the
  **Agent** column, and a drawer notice reading `Agent collection failed.` (or
  `Agent authentication failed.` for `unauthorized`). Explicit `stale` status
  stays under quiet staleness even if an older error lingers. Machine search
  matches `collection error` exclusively for collection-errored hosts while
  `stale data` continues to match all impaired hosts.
- On **Machines → VMs**, an inline warning banner above the VMs table reports
  `Host agent telemetry is stale for <host>. VM states and metrics shown for affected guests are last known values.`,
  and affected guests carry an inline `stale · <age>` (or `stale`) cue and
  `Host agent has not reported recently` detail notice until their host agent
  recovers, inheriting explicit backend/agent staleness from the parent host
  without letting an unrelated impaired source falsely mark the VM stale.
- **Server-anchored staleness clocks:** Both the 5-minute check and the silence
  ages (`Stale · <age>`, `stale · <age>`, banners and drawer notices) use the
  Pulse server's clock. A wrong clock on the computer you are viewing from cannot
  mark live agents as stale or hide ones that are.

### Windows CPU and motherboard temperatures

Windows does not expose dependable built-in CPU or motherboard temperature
readings. The Unified Agent can import those readings from
[LibreHardwareMonitor](https://github.com/LibreHardwareMonitor/LibreHardwareMonitor),
which supplies the required driver-backed hardware access:

1. Run LibreHardwareMonitor as Administrator on the Windows host.
2. Keep its HTTP port at the default `8085`.
3. Select **Options → Remote Web Server → Run**.
4. Do not permit inbound network access to port `8085` in Windows Firewall.
   Pulse connects only to `http://127.0.0.1:8085/data.json`.

LibreHardwareMonitor's web authentication must remain disabled for this
loopback-only integration. Pulse uses a fixed local URL, follows no redirects,
and accepts only bounded, validated CPU and motherboard Celsius readings.
If LibreHardwareMonitor is stopped, unavailable, or returns unsupported data,
the rest of the Windows host report continues normally.

Native Windows Storage reliability counters remain the source for supported
physical-disk temperatures. NVIDIA GPU telemetry continues to come directly
from `nvidia-smi`; Pulse deliberately ignores LibreHardwareMonitor GPU and
storage nodes to avoid duplicate or ambiguously correlated readings.

## External Probes (Pro)

With the Pro `external_probe` entitlement, availability checks configured in
Pulse can run from one or more connected agents. Open **Settings → Monitoring →
Availability checks**, or **Availability** once you have a check, and select the agents under **Observation locations** in the check
editor. Keep **This Pulse server** selected for a local observation too,
or deselect it for agent-only checks. Each location keeps its own evidence; a
failure on one path is not a universal outage.

To observe a service from outside its local network, deploy the agent on a
machine elsewhere — a cloud VM, a Docker host at another location — and assign
checks to it. **The agent does not send notifications directly.** The
Pulse server must be running and able to reach the notification destination;
target failures are evaluated there through your normal alert routes.

There is nothing to configure on the agent itself. Assignments arrive through
the agent's signed remote configuration, the agent runs each check on its
configured interval, and results are delivered with its regular reports.
Results waiting for delivery use a bounded **in-memory** queue of up to 200
observations across the agent's checks. Oldest pending observations are dropped
when it fills, and an agent restart loses the queue; it is not a complete outage
record. If reports stop arriving, the affected location becomes indeterminate ("no recent
report from probe agent"). This is missing evidence, not proof the target is
down. The missing-report window is the
longer of **five minutes or three check intervals**. During normal server
evaluation, eligible stale probes raise one
`availability_probe_unavailable` warning per disconnected probe, regardless of
how many checks it owns. Pulse measures that reporting window from server receipt
time rather than the agent's clock, so clock skew cannot create or conceal the
disconnect. That warning uses the normal email, webhook, Apprise, and
recovery-notification pipeline, subject to alert and connectivity policies.
The alert identity belongs to the probe agent, so adding or removing an assigned
check does not resolve and reopen it.

When the host heartbeat itself is offline, Pulse keeps the existing
host-offline alert as the single canonical incident and suppresses the
probe-results warning, rather than producing two normal alerts for the same
agent failure.

If Pulse itself stops or loses outbound connectivity, the external agent cannot
deliver Pulse alerts in its place. Configure an
[external watchdog](TROUBLESHOOTING.md#no-alert-when-pulse-power-or-internet-goes-down)
outside the shared power/network failure, with an independently reachable
notification destination. Verify recipient delivery in an authorised test
environment, not by interrupting a production site.

Existing paired Pulse Mobile/Relay users retain their current push path until
**31 March 2027**. Relay is no longer sold. Its instance-disconnect push does not
evaluate individual targets while Pulse is offline, and is not a permanent
substitute for the watchdog. See [Mobile retirement](RELAY.md).

If the external-probe entitlement lapses, checks resume on the Pulse server,
not the agent. That changes the observation location and may change the result;
see the [configuration guide](CONFIGURATION.md#external-probes-pro).

The module appears as `availability` in the agent's module status when at
least one check is assigned.

Note for ICMP (ping) checks: the probe uses the system `ping` binary. In
containers or hardened service units without `CAP_NET_RAW`, ICMP checks fail;
prefer TCP or HTTP checks there, or grant the capability. See "ICMP probe
privileges" in docs/CONFIGURATION.md.

## Custom metrics

The host module can report numeric, boolean, and timestamp metrics produced by
local executables or HTTP(S) REST endpoints. This is intended for site-specific
signals such as queue depth, UPS load, service status, DNS update age, or a
backup timestamp that Pulse cannot collect natively.

Create a private YAML file:

```yaml
version: 1
sensors:
  - id: queue_depth
    name: Queue depth
    command: /usr/local/libexec/pulse-queue-depth
    unit: items
    interval: 1m
    timeout: 2s
    warningAbove: 20
    criticalAbove: 50
    alertOnError: true

  - id: main_dns_update
    name: Main DNS update
    group: Main server
    subgroup: Domain
    kind: timestamp
    url: https://metrics.example.net/dns/main
    interval: 1m
    timeout: 2s
    staleAfter: 10m
    warningAbove: 3600
    criticalAbove: 7200

  - id: checkout_online
    name: Checkout service
    group: Main server
    subgroup: Service statuses
    kind: boolean
    url: http://monitoring.internal/checkout
    criticalBelow: 0.5
```

Then start or restart the agent with
`--custom-sensors-file /etc/pulse/custom-sensors.yaml`, or set
`PULSE_CUSTOM_SENSORS_FILE` to that absolute path. Each metric configures
exactly one source:

- `command`: an absolute executable path. It receives no arguments and writes
  one scalar to standard output.
- `url`: an absolute HTTP(S) URL polled with `GET`. Redirects are not followed,
  non-2xx responses fail, and the response is limited to 4 KiB.

REST endpoints can return a plain scalar or a JSON object:

```json
{"value": 42.5, "observedAt": "2026-07-30T20:00:00Z"}
```

`value` may be a number, string, or boolean. `observedAt` is optional RFC3339
source time. When `staleAfter` is configured, older source data becomes a stale
error and follows `alertOnError`. Use `staleAfter` only with `url`. The agent
refuses it on a `command` metric.

`kind` defaults to `number`. Boolean metrics accept true/false, 1/0, yes/no,
on/off, up/down, and online/offline; Pulse stores true as 1 and false as 0, so
`criticalBelow: 0.5` alerts when a service is offline. Timestamp metrics accept
RFC3339 or Unix seconds, display time since the event, and apply thresholds to
the age in seconds. Optional `group` and `subgroup` values organize labels in
the **Custom Metrics** card.

The agent evaluates optional `warningAbove`, `criticalAbove`, `warningBelow`,
and `criticalBelow` thresholds locally. Pulse displays the typed value and unit
under **Custom Metrics** and creates normal warning/critical alerts. A collection
failure alerts by default; set `alertOnError: false` to make failures
report-only. If a probe fails after a successful reading, the last good value is
shown as stale with its original observation time.

Configuration is deliberately local-only. The Pulse server and remote agent
configuration cannot supply commands, URLs, or arguments. The file is limited
to 32 metrics. Intervals must be between 10 seconds and 24 hours (default 5
minutes). Timeouts must be between 100 milliseconds and 10 seconds (default 3
seconds) and shorter than the interval.
`staleAfter` must be between 10 seconds and 30 days. At most four probes run
concurrently, output is bounded, HTTP credentials in URLs are rejected, and
each executable is revalidated before use. Standard TLS certificate validation
applies to HTTPS endpoints; use network policy to constrain destinations where
required.

On POSIX systems, the YAML file must be a regular, non-symlink file owned by
the agent service user with no group/other permissions (normally mode `0600`).
Commands must also be regular, non-symlink files owned by the service user, not
group/other writable, and have an executable bit. The directory that holds the
YAML file and each command's directory must be owned by the service user, not be
a symlink, and not be group/other writable. If any check fails, the agent does
not start. On a machine that also runs the Pulse server, `/etc/pulse` normally
belongs to the `pulse` user, so use a root-owned directory such as
`/etc/pulse-agent` there. For example:

```bash
sudo chown root:root /etc/pulse/custom-sensors.yaml /usr/local/libexec/pulse-queue-depth
sudo chmod 0600 /etc/pulse/custom-sensors.yaml
sudo chmod 0700 /usr/local/libexec/pulse-queue-depth
```

## Configuration

| Flag | Env Var | Description | Default |
|------|---------|-------------|---------|
| `--url` | `PULSE_URL` | Pulse server URL | `http://localhost:7655` |
| `--token` | `PULSE_TOKEN` | API token. Required when enrolling (`--enroll`); otherwise the `token` file in the state directory is used when unset | *(none)* |
| `--enroll` | - | Exchange a bootstrap token for a runtime token on first start (used by deploy wizard flows) | `false` |
| `--observers-file` | `PULSE_OBSERVERS_FILE` | Private JSON file defining report-only destinations | *(none)* |
| `--custom-sensors-file` | `PULSE_CUSTOM_SENSORS_FILE` | Private YAML file defining command/REST custom metrics and thresholds | *(none)* |
| `--token-file` | - | Read API token from file | *(unset)* |
| `--interval` | `PULSE_INTERVAL` | Reporting interval | `30s` |
| `--enable-host` | `PULSE_ENABLE_HOST` | Enable host metrics | `true` |
| `--enable-docker` | `PULSE_ENABLE_DOCKER` | Enable Docker / Podman metrics | `false` (auto-detect if not configured) |
| `--docker-runtime` | `PULSE_DOCKER_RUNTIME` | Preferred Docker / Podman runtime: `auto`, `docker`, or `podman`. `docker` only uses an endpoint that reports Docker. `podman` is tried first, but if no Podman socket answers the agent falls back to a Docker endpoint and reports it as `docker` | `auto` |
| `--enable-kubernetes` | `PULSE_ENABLE_KUBERNETES` | Enable Kubernetes metrics | `false` (installer auto-detect if not configured) |
| `--enable-proxmox` | `PULSE_ENABLE_PROXMOX` | Enable Proxmox integration | `false` |
| `--proxmox-type` | `PULSE_PROXMOX_TYPE` | Proxmox type: `pve` or `pbs` | *(auto-detect)* |
| `--proxmox-backups-from-pbs` | `PULSE_PROXMOX_BACKUPS_FROM_PBS` | From `v6.12.0`: leave `PVEDatastoreAdmin` off this agent's Proxmox VE token because a PBS connection supplies backups. See [Keep the PVE token read-only](PBS.md#keep-the-pve-token-read-only) | `false` |
| `--disable-cluster-peer-sensors` | `PULSE_DISABLE_CLUSTER_PEER_SENSORS` | Skip SSH sensor collection from Proxmox cluster peers | `false` |
| `--enable-apt-update-checks` | `PULSE_ENABLE_APT_UPDATE_CHECKS` | Allow the local APT upgrade simulation and report its results to Pulse and configured observers | `false` |
| `--enable-commands` | `PULSE_ENABLE_COMMANDS` | Enable Pulse command execution: Docker / Podman container actions from the UI (start/stop/restart/update), Patrol actions, starting a stopped Proxmox guest after an admin approves it, and Proxmox LXC Docker inventory (disabled by default) | `false` |
| `--command-authority` | `PULSE_COMMAND_AUTHORITY` | Local command authority ceiling: `monitoring-only`, `command-capable`, or `legacy` | *(derived from flags)* |
| `--disable-commands` | `PULSE_DISABLE_COMMANDS` | **Deprecated** (commands are disabled by default) | - |
| `--disk-exclude` | `PULSE_DISK_EXCLUDE` | Device name/path or mount point patterns to exclude from disk and S.M.A.R.T. monitoring (repeat the flag, or separate values with commas in the variable) | *(none)* |
| `--disk-include` | `PULSE_DISK_INCLUDE` | Device name/path or mount point patterns to include despite automatic filesystem filtering (repeat the flag, or separate values with commas in the variable) | *(none)* |
| - | `PULSE_SMARTCTL_PATH` | Absolute path of the `smartctl` used for S.M.A.R.T. collection. Least-privilege installs made with `--grant-smart` set this to their own helper, so leave it alone there | *(`smartctl` on the service `PATH`)* |
| `--kubeconfig` | `PULSE_KUBECONFIG` | Kubeconfig path (optional) | *(auto)* |
| `--kube-context` | `PULSE_KUBE_CONTEXT` | Kubeconfig context (optional) | *(auto)* |
| `--kube-include-namespace` | `PULSE_KUBE_INCLUDE_NAMESPACES` | Limit namespaces (repeat the flag, or separate values with commas in the variable, wildcards supported) | *(all)* |
| `--kube-exclude-namespace` | `PULSE_KUBE_EXCLUDE_NAMESPACES` | Exclude namespaces (repeat the flag, or separate values with commas in the variable, wildcards supported) | *(none)* |
| `--kube-include-all-pods` | `PULSE_KUBE_INCLUDE_ALL_PODS` | Include all non-succeeded pods | `false` |
| `--kube-include-all-deployments` | `PULSE_KUBE_INCLUDE_ALL_DEPLOYMENTS` | Include all deployments, not just problems | `false` |
| `--kube-max-pods` | `PULSE_KUBE_MAX_PODS` | Max pods per report | `200` |
| `--disable-auto-update` | `PULSE_DISABLE_AUTO_UPDATE` | Disable auto-updates | `false` |
| `--disable-docker-update-checks` | `PULSE_DISABLE_DOCKER_UPDATE_CHECKS` | Disable Docker image update detection | `false` |
| `--disable-registry-credentials` | `PULSE_DISABLE_REGISTRY_CREDENTIALS` | Do not read host Docker credentials (config.json / credential helpers) for registry update checks | `false` |
| `--enable-failure-logs` | `PULSE_ENABLE_FAILURE_LOGS` | Report the last log lines of a container that has failed, masked and cut short. Log text leaves this host. Only this setting turns it on; the server cannot. The installer takes `--enable-failure-logs` and `--disable-failure-logs` and keeps the choice across updates | `false` |
| `--enable-live-logs` | `PULSE_ENABLE_LIVE_LOGS` | Allow Pulse administrators to request a bounded, masked log tail from a container on this host | `false` |
| `--docker-compose-sources` | `PULSE_DOCKER_COMPOSE_SOURCES` | Path to the host-owned Compose project source registry | *(none)* |
| `--deploy-ssh-user` | `PULSE_DEPLOY_SSH_USER` | SSH user for peer deploy fan-out (non-root requires passwordless sudo) | `root` |
| `--cacert` | `PULSE_CACERT` | Path to a custom CA bundle for agent HTTPS transport | *(system trust store)* |
| `--server-fingerprint` | `PULSE_SERVER_FINGERPRINT` | Expected Pulse server TLS certificate SHA-256 fingerprint for certificate pinning | *(none)* |
| `--insecure` | `PULSE_INSECURE_SKIP_VERIFY` | Skip TLS verification | `false` |
| `--allow-plaintext-http` | `PULSE_AGENT_ALLOW_PLAINTEXT_HTTP` | Allow plain HTTP to a Pulse server at an address that is not local. Local-network Pulse URLs (private IP, single-label, `.local`/`.lan`/`.home`/`.home.arpa`/`.internal`, or resolves to private addresses) already work over HTTP for the primary URL without this flag. The flag extends plain HTTP to any host, including servers numbered from public IP space. Sends the API token in cleartext; only for networks you fully control. Report-only observers still need their own `allowPlaintextHTTP` opt-in | `false` |
| `--hostname` | `PULSE_HOSTNAME` | Override hostname | *(OS hostname)* |
| `--agent-id` | `PULSE_AGENT_ID` | Unique agent identifier | *(saved ID, then machine ID)* |
| `--agent-id-file` | `PULSE_AGENT_ID_FILE` | Path to a file storing the agent identifier (read on start, written on first start). Mount this file or `--state-dir` as a volume to keep identity stable across container recreation | `<state-dir>/agent-id` |
| `--state-dir` | `PULSE_STATE_DIR` | Persistent state directory for saved agent identity, runtime/saved token, and report buffers | `/var/lib/pulse-agent` (Linux/macOS), `%ProgramData%\Pulse` (Windows). The installer uses `/boot/config/plugins/pulse-agent` on Unraid, `<data-volume>/.pulse-agent` on QNAP and `/data/pulse-agent` on TrueNAS |
| `--report-ip` | `PULSE_REPORT_IP` | Override reported IP (multi-NIC) | *(auto)* |
| `--disable-ceph` | `PULSE_DISABLE_CEPH` | Disable local Ceph status polling | `false` |
| `--tag` | `PULSE_TAGS` | Apply tags (repeat the flag, or separate values with commas in the variable, at most 32, each up to 64 bytes) | *(none)* |
| `--log-level` | `LOG_LEVEL` | Log verbosity (`debug`, `info`, `warn`, `error`) | `info` |
| `--log-file` | `PULSE_LOG_FILE` | Write rotating JSON logs to this file | *(stderr / journal)* |
| `--health-addr` | `PULSE_HEALTH_ADDR` | Health/metrics server address | `127.0.0.1:9191` |

**The installer does not accept every flag in this table.** `install.sh` stops
with `Unknown argument` for an agent flag it does not know, such as `--tag`,
`--docker-runtime`, `--custom-sensors-file`, `--enable-live-logs`,
`--disable-ceph` or `--log-level`. Run the installer with `--help` to see the
ones it takes. Set the others through their environment variable on the service,
so that updates keep them. With systemd, add them to a drop-in as shown in
[Agent log level](#agent-log-level). On OpenRC, put `export NAME=value` in
`/etc/conf.d/pulse-agent`. With SysV init, put `NAME=value` in
`/etc/default/pulse-agent`.

Use `--health-addr :9191` only when another host must scrape the
health/metrics endpoint over the network. Use `--health-addr ""` or
`PULSE_HEALTH_ADDR=off` (`none` and `disabled` are also accepted) to disable
that listener.

**Token resolution order**: `--token` → `--token-file` → `PULSE_TOKEN` → the `token` file in the state directory (`<state-dir>/token`). The `--state-dir` row above lists the default directory for each platform.

An explicitly selected token file must be readable by the agent service and
contain a non-empty bare token, not quotes or a `PULSE_TOKEN=` assignment.
Surrounding whitespace is ignored. A missing, unreadable or empty selected file
stops startup rather than using an environment or implicit state-file token.
The startup error does not print the file path or token. With `--enroll`, a
previously stored non-empty `runtime.token` still takes precedence, so removing
the bootstrap file does not break ordinary agent restarts. Do not share token
contents, service environment contents or token hints when asking for help.

### Agent log level

The default `info` level records normal lifecycle and connection messages.
Use `warn` to retain warnings and errors while suppressing routine messages;
log level does not change collection, reporting, alerts, or notifications.

For an agent installed as a Linux systemd service, use a persistent drop-in
instead of editing the generated unit (which an agent update may replace):

```bash
sudo systemctl edit pulse-agent
```

Add the following content, then save and exit:

```ini
[Service]
Environment="LOG_LEVEL=warn"
```

Apply and verify the change:

```bash
sudo systemctl daemon-reload
sudo systemctl restart pulse-agent
```

These are configuration changes, not evidence-collection steps: apply them in
a suitable maintenance window, not just to file a report. Inspect the existing
journal with the [bounded agent log reader](#collect-agent-logs-safely).
Start with the current log level; changing it to `debug` can expose more private
details and a restart changes the run being investigated. Do not enable debug
logging or restart the agent merely to manufacture a missing diagnostic entry.
For a container agent, set `LOG_LEVEL=warn` in the container
environment and recreate the container. Pro installations can also manage
`log_level` with an [agent configuration profile](CENTRALIZED_MANAGEMENT.md).

## Observer destinations

Observer destinations receive the same already-collected host, Docker/Podman,
and Kubernetes reports. Collection runs once per interval. Delivery, retries,
and persisted host-report buffers are isolated per destination, so an observer
outage does not replay or block the primary stream. Observer responses cannot
change configuration, execute commands, enroll the agent, or select updates.

**Report-only is a control boundary, not a redaction boundary.** Each observer
receives the enabled modules' reports, including their infrastructure identities
and metadata; this is not a reduced or anonymised copy. Choose only destinations
allowed to hold that data. Adding an observer does not replace the primary
server, and its delivery health does not establish primary delivery or recovery.

### Choose telemetry only or Proxmox registration

For an additional telemetry destination, explicitly set **`provisionProxmox` to
`false`**, as in this example. Create a separate API token on that observer and
store it in its own absolute-path file; do not reuse the primary server's token.
On Unix, both the JSON file and token files must be regular, non-symlink files
with no group or other permissions (for example mode `0600`). They must be
readable by the actual agent service account. Use a private editor, not a token
in a command, URL, JSON field or issue report.

```json
{
  "version": 1,
  "observers": [
    {
      "name": "dev",
      "url": "https://pulse-dev.example.test",
      "tokenFile": "/etc/pulse-agent/dev-observer.token",
      "serverFingerprint": "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
      "provisionProxmox": false
    }
  ]
}
```

The fingerprint above is a placeholder, not a trusted certificate. Obtain the
observer's actual fingerprint through a separately trusted path, or use
`caCertPath` for a verified CA file. Keep HTTPS verification enabled. A
certificate error is not a reason to enable `insecureSkipVerify` or change to
HTTP. Every non-loopback HTTP observer, including a private-LAN address,
requires its own `allowPlaintextHTTP` opt-in; that sends its API token and
reports in cleartext. The primary server's HTTP consent does not authorise an
observer.

When Proxmox integration is enabled, choose what the observer can read:

- **`"provisionProxmox": false`** keeps host, Docker/Podman and Kubernetes
  reports. The agent skips Proxmox registration and does not open a Proxmox
  proxy channel to this observer.
- **`true`, or the field omitted** includes this observer in Proxmox setup and
  periodic registration checks. From `v6.12.0-beta.1`, the agent also opens a
  read-only channel so the observer can query the local PVE or PBS API.

**Omitting the field defaults to `true`, not telemetry only.** Choose `false`
if the observer should only receive reports. Don't grant extra permissions
to make reports appear.

**Automatic registration.** Each observer has its own registration directory.
With sufficient privileges the agent can create or rotate a separate Proxmox
token and register its credentials with that Pulse server. Pulse must answer
the registration check first. An unavailable server leaves the token unchanged.

**Local API reads.** The agent looks in the observer's directory first. If
the file for that API is missing, it can use the **primary Proxmox token**
on the host instead. The proxy sends the readings to the observer, not the
token. Only enable this for observers you trust with those readings.

**Running without root.** For ordinary inventory use a read-only token
(`PVEAuditor` for PVE or `Audit` for both the PBS user and token). Read-only
PVE access doesn't list local backup archives. Supply the token in
`proxmox-pve-proxy.json` or `proxmox-pbs-proxy.json` in the agent's state
directory (normally `/var/lib/pulse-agent`). Use a private editor and a file
owned by the service account with mode `0600`. Set the JSON string fields `token_id`
and `token_value` to the token ID and secret. With that file in place the
unprivileged agent skips automatic registration for that API. On the observer,
[choose the agent on an existing connection](AGENT_SECURITY.md#choose-the-polling-route-in-settings).

Changing the field to `false` is not revocation of a previously issued Proxmox
token, removal of an existing Pulse connection, or deletion of reports already
stored by the observer. Plan any intended credential or connection retirement
separately, preserving the primary's access and monitoring; do not delete agent
state or re-enrol it to change this choice.

### Apply and check the intended destination

For a planned installation, pass
`--observers-file /etc/pulse-agent/observers.json` through the
[private-file installation procedure](#private-file-installation-linux-macos-and-nas).
For an existing service, preserve its primary URL, credential, identity and
other saved settings when scheduling the change; do not reinstall or restart
merely to diagnose missing reports. Follow [backup safety](VM_DISK_MONITORING.md#backup-safety)
if a guest or freeze/thaw operation is uncertain.

Per-destination delivery status is exported on the health listener as
`pulse_agent_destination_configured` and
`pulse_agent_destination_delivery_up`, labelled by module, destination, and
role. Check the intended destination and ordinary report timestamps separately;
a configured destination is not an accepted report, and accepted agent
telemetry is not confirmation of PVE/PBS registration. For a refused report,
use the [401/403 reporting checks](#agent-lookup-returns-http-401-or-403), not
broader permissions or another setup attempt.

### Advanced Flags

- `--version`: Print the agent version and exit.
- `--release-identity`: Print the embedded release identity and exit.
- `--self-test`: Perform a self-test and exit (used during auto-update).
- `--validate-url`: Validate the primary Pulse URL policy and exit without reading credentials, writing state, or starting modules (exits `65` when the URL policy rejects the address).

## Auto-Detection

Auto-detection behavior:

- **Host metrics**: Enabled by default.
- **Docker/Podman**: Enabled automatically by the agent if Docker/Podman is detected and `PULSE_ENABLE_DOCKER` was not explicitly set. A local `--enable-docker=false` or `PULSE_ENABLE_DOCKER=false` is a hard opt-out and is not re-enabled by auto-detection or remote profile config. The Windows service does not detect Docker. Add `-EnableDocker $true -EnableHost $true` when you install it.
- **Kubernetes**: Enabled automatically by the installer when a kubeconfig is detected and none of `--enable-kubernetes`, `--disable-kubernetes` or `--kubeconfig` was passed. The Linux/macOS installer (`install.sh`) does not read `PULSE_ENABLE_KUBERNETES` from the environment; pass `--disable-kubernetes` to opt out at install time.
- **Proxmox**: Enabled automatically by the installer when Proxmox is detected. Type auto-detects `pve` vs `pbs` if not specified.

To disable auto-detection, explicitly set the relevant flags or env vars, for example:

- `--enable-docker=false` or `PULSE_ENABLE_DOCKER=false`
- `--enable-kubernetes=false` or `PULSE_ENABLE_KUBERNETES=false` (the Linux/macOS installer honours only the flag at install time)
- `--enable-proxmox=false` or `PULSE_ENABLE_PROXMOX=false` for the agent binary and `install.ps1`. `install.sh` ignores the environment variable; pass `--enable-proxmox=false` or `--disable-proxmox` to it instead.

### Inside-Guest Runtime Boundaries

Docker/Podman inside a VM or LXC is monitored from inside that guest. Install the
Unified Agent in the guest when you want full Docker host, container, service,
and task inventory on the Docker page.

Pulse does not use a Proxmox node agent to look inside LXCs by default. The
node agent does automatically collect filesystem capacity for running LXCs
when the local `pct` tool is available. The current collector first uses
socket-free cgroup v2 and `/proc` discovery plus bounded mount probes. A
root or explicitly `--grant-pct` collector can fall back to `pct list` and
`pct df <vmid>` (with `lxc-info` where permitted); those commands cannot recover readings inside the isolated
typed helper. See [helper-backed LXC readings](AGENT_SECURITY.md#proxmox-lxc-filesystem-readings-with-the-typed-helper)
for partial, unavailable and older-helper results. Do not remove `PrivateNetwork`
or broaden the agent's privileges to clear a missing reading. This capacity reading reports only mount
keys, volume labels, mount paths, and capacity/usage values; it does not run
commands inside a guest or read guest files.
Package update checks are separate and off by default. With both those checks and
remote commands on, the node agent does run [APT commands inside its LXCs](AGENT_SECURITY.md#package-updates-on-a-command-enabled-collector). Stopped LXCs retain the normal
API-derived disk view.

The optional Proxmox-side LXC Docker hint is off unless the Pulse server is started
with `PULSE_ENABLE_PROXMOX_GUEST_DOCKER_DETECTION=true`. That hint uses
`pct exec` only to check whether `/var/run/docker.sock` exists in a running LXC;
it does not enumerate containers, images, environment variables, files, or
processes. The stronger Proxmox-side LXC Docker inventory path is separately
disabled by default. An admin can turn it on with the **Discover Docker in
LXC guests** toggle in Settings → System → General, or the server can be
started with `PULSE_ENABLE_PROXMOX_GUEST_DOCKER_INVENTORY=true`, which locks
the toggle to the environment value. Use either path only when
operators are comfortable with Proxmox-side guest probing.

## Installation Options

These commands use the protected token file and successfully downloaded,
inspected installer from [Private-file installation](#private-file-installation-linux-macos-and-nas).
Use the same HTTPS address in preparation and installation. The flags below
choose collectors; they do not grant command execution.

### Simple Install (host + Docker auto-detect)
```bash
bash "$HOME/.config/pulse/agent-install.sh" \
  --url https://pulse.example.com \
  --token-file "$HOME/.config/pulse/agent-token"
```

### Proxmox VE Node (explicit profile)
```bash
bash "$HOME/.config/pulse/agent-install.sh" \
  --url https://pulse.example.com \
  --token-file "$HOME/.config/pulse/agent-token" --enable-proxmox --proxmox-type pve
```

### Proxmox Backup Server Node (explicit profile)
```bash
bash "$HOME/.config/pulse/agent-install.sh" \
  --url https://pulse.example.com \
  --token-file "$HOME/.config/pulse/agent-token" --enable-proxmox --proxmox-type pbs
```

### Force Enable Docker (if auto-detection fails)
```bash
bash "$HOME/.config/pulse/agent-install.sh" \
  --url https://pulse.example.com \
  --token-file "$HOME/.config/pulse/agent-token" --enable-docker
```

### Disable Docker (even if detected)
```bash
bash "$HOME/.config/pulse/agent-install.sh" \
  --url https://pulse.example.com \
  --token-file "$HOME/.config/pulse/agent-token" --enable-docker=false
```

### Host + Kubernetes Monitoring
```bash
bash "$HOME/.config/pulse/agent-install.sh" \
  --url https://pulse.example.com \
  --token-file "$HOME/.config/pulse/agent-token" --enable-kubernetes
```

### Docker Monitoring Only
```bash
bash "$HOME/.config/pulse/agent-install.sh" \
  --url https://pulse.example.com \
  --token-file "$HOME/.config/pulse/agent-token" --enable-host=false --enable-docker
```

To switch an agent that already reports the whole machine, do these in order:

1. On **Machines**, open the machine's actions menu and choose **Remove from
   Pulse**. This removes its Docker containers from Pulse too, and stops the
   agent reporting.
2. In **Settings → Infrastructure → Install on a host**, choose **Generate
   token** and save the new token in the token file. A token created before the
   removal stays blocked.
3. Run the command above. A new install does not keep the agent's earlier
   options, so add any others you still need.

If you only change the options and skip the removal, Pulse treats the machine as
offline and can still raise an offline alert for it.

### Exclude Specific Disks from Monitoring
```bash
# Exclude whole block devices by name or path
pulse-agent --disk-exclude sda --disk-exclude /dev/sdb

# Exclude specific mount points
pulse-agent --disk-exclude /mnt/backup --disk-exclude /var/run/samba/fd

# Exclude using patterns (prefix match)
pulse-agent --disk-exclude '/mnt/pbs*'  # Matches /mnt/pbs-data, /mnt/pbs-backup, etc.

# Exclude using patterns (contains match)
pulse-agent --disk-exclude '*pbs*'  # Matches any path containing 'pbs'

# Via environment variable (comma-separated)
PULSE_DISK_EXCLUDE=/dev/sda,*pbs*,/var/run/samba/fd
```

**Pattern types:**
- Exact: `/dev/sda`, `sda`, or `/mnt/backup` - matches that device path, device name, or mount point
- Prefix: `/dev/nvme*` or `/mnt/ext*` - matches device paths or mount points with that prefix
- Contains: `*cache*` or `*pbs*` - matches device paths, device names, or mount points containing that text

Exclusions are applied before filesystem usage, disk I/O, and S.M.A.R.T. collection.
On linked Proxmox hosts, matching physical-disk health and SSD wear alerts are
also suppressed.

### Include an Automatically Filtered Filesystem

Pulse normally filters pseudo-filesystems such as `tmpfs` to keep system mounts
out of disk monitoring. A specific mount can be opted back in when its capacity
matters, such as a log2ram volume mounted at `/var/log`.

```bash
# Repeat the flag for each mount
pulse-agent --disk-include /var/log --disk-include /mnt/ramdisk

# Via environment variable (comma-separated)
PULSE_DISK_INCLUDE=/var/log,/mnt/ramdisk
```

Do not put a comma-separated list in the flag. The agent reads it as one
pattern, so it matches neither mount. In a systemd override, set the variable
once with every mount in it, because a second `Environment=` line for the same
variable replaces the first.

Include patterns use the same exact, prefix, and contains matching rules as
exclusions. They only override automatic filesystem filtering. An explicit
`--disk-exclude` match still wins.

## S.M.A.R.T. Disk Health

The agent can report S.M.A.R.T. disk temperatures, health status, identity, and normalized health counters when running in Agent mode. This requires:

1. **smartmontools** installed on the host:
   ```bash
   # Debian/Ubuntu
   apt install smartmontools

   # RHEL/CentOS
   yum install smartmontools

   # Alpine
   apk add smartmontools
   ```

2. The agent must have permission to run `smartctl` (typically requires root)

**Notes:**
- The agent does not wake a disk that is in standby. Physical Disks shows its health as **Standby**, with no temperature, and the health verdict returns when the disk is next active
- S.M.A.R.T. data is collected alongside other host metrics and can enrich the Physical Disks view with temperature, stable disk identity, power-on hours, SSD life, pending sectors, media errors, and related counters
- When an NVMe drive reports a 128-bit SMART counter (`media_errors`, `power_on_hours`, `power_cycles`, or `unsafe_shutdowns`) above the 64-bit reporting limit, the agent keeps the drive's health, temperature, wear, and remaining SMART readings instead of dropping the record. Disk details show any capped counter as **At or above reporting limit** rather than claiming an exact count, and capped media errors still raise the critical media-error warning (`Media errors detected (count at or above reporting limit)`)
- When a host agent stops updating, hits a collection error, or backend health reports stale disk telemetry, Physical Disks (and **Physical Disks & SMART** cards inside guest, machine, and host drawers) switch clear disks from **Healthy** or **Online** to amber **Stale** (moving them out of **Healthy** into **Attention** and **Warning**), keep **Replace Now** and **Needs Attention** verdicts visible with an inline amber **Stale data** cue, style stale temperatures and SSD **Life remaining** as muted last-known values so they never trigger **Running Hot**, and display an inline `Stale data. Retained last-known disk readings.` notice while deferring temperature and SMART history charts until fresh agent reports arrive. For an explicit collection failure, clear disks and inline fault cues show **Poll failed** instead of **Stale** or **Stale data**, and the detail notice leads with `Poll failed. Retained last-known disk readings.` together with any reported poll error. An availability-only probe stall does not mark physical disks stale while their primary agent or Proxmox telemetry source remains online
- If the agent cannot find `smartctl`, it skips S.M.A.R.T. collection and reports everything else as usual. When smartctl is installed outside the service's `PATH`, for example an Entware build in `/opt/bin` on a NAS, set `PULSE_SMARTCTL_PATH` to its absolute path with a systemd drop-in (the same steps as [Agent log level](#agent-log-level)) and restart the agent
- Some NAS vendors ship older smartctl builds, such as smartctl 6.5 on Synology DSM. When a build rejects JSON output, the agent repeats the probe in text mode. When it rejects `-n standby,3`, the agent repeats it with plain `-n standby`, so a sleeping disk is still not woken. Text mode reads the same SATA counters, such as reallocated and pending sectors, so disk health alerts work there too
- On Linux, the agent leaves out NVMe volumes attached over a network (NVMe over TCP, RDMA or Fibre Channel). They are not disks in this machine, so check their health on the storage server that provides them
- **Disk exclusions** (`--disk-exclude` / `PULSE_DISK_EXCLUDE`) also apply to S.M.A.R.T. monitoring.
  Use patterns like `sda`, `/dev/sdb`, `nvme*`, or `*cache*` to exclude specific block devices.

### Disk health alerts

Disk health alerts are on by default for machines that run the agent. Change the
limits in **Alerts → Thresholds**, on the **Machines** tab, under **SMART alert rules**.

| Alert | Default |
| --- | --- |
| Failed SMART health | On |
| Reallocated, pending and uncorrectable sectors, and media errors | A count of `1` or more |
| CRC errors | A rise of `1` or more between reports |
| SSD life remaining | Warning below `10%`, critical at `5%` or less |
| NVMe spare | Warning below `20%`, critical at `10%` or less |
| Disk temperature | `70°C` for NVMe, `65°C` for SAS, `55°C` for SATA |

CRC errors usually point at the cable or connector, not at the disk itself.

## Auto-Update

Eligible v6 agents check the Pulse server for updates shortly after startup,
every hour while running, and when a server report acknowledgement advertises a
newer server version.
The check is asynchronous: updating the Pulse server changes the target version,
but does not prove every agent is online, eligible, or already current. When a
new version is available:

1. Agent downloads the new binary from the Pulse server
2. Verifies the checksum
3. Verifies the release signature when trusted update keys are embedded
4. Runs the downloaded binary with `--self-test`
5. Replaces itself atomically (with backup)
6. Restarts with the same configuration

If the new version keeps stopping before it has run for two minutes, the agent
goes back to the previous version. It waits at least an hour before it tries
the same update again.

Use the manual update path for v5 agents and agents with auto-update disabled.
On a host that still runs a v5 agent, the manual command
served by Pulse v6.4.5 to v6.10.0, v6.11.0-beta.1 or v6.11.0-beta.2 can stop
with no output just after its preflight checks. Follow the
[v5 agent upgrade steps](UPGRADE_v6.md#do-i-need-to-uninstall-my-existing-pulse-unified-agents-first)
instead of running it again. For a failed or uncertain update, first follow
[Agent Not Updating](#agent-not-updating); a manual command is not a diagnostic
retry or a repair for every automatic-update failure. For a planned manual
update, open an outdated-agent notice or **Agent Doctor** at
`/settings/infrastructure/agent-doctor` (legacy
`/settings/infrastructure?agentDoctor=1` links still open the same page) and
copy the command for each reported host. Pulse does not remotely execute those
commands.

If Agent Doctor asks you to **Generate token**, select the affected
installation first if a list is shown. Generating the token opens a dialog
with the token; it does not copy the command. Close the dialog, open that
agent's details and use the copy button beside its update or
authentication-repair command. Keep the token and the copied command private.

If your Pulse server uses a self-signed or private certificate, then from
`v6.12.0` you can open **Connection options** on the Agent Doctor page before you copy a command. Give
the CA certificate's path on that host, or skip certificate verification if that
is how the agent already connects. Every command on the page then uses that
choice.

**Keep a deliberate Proxmox opt-out on manual Linux updates.** Current
installers preserve the selected agent's installed Proxmox setup choice during
`--update` (keeping an unmarked install off with `--enable-proxmox=false`).
Older installers (including v6.8.0 and v6.9.0) may detect Proxmox again when
the opt-out is absent from saved service arguments, so passing
`--disable-proxmox` alongside `--update` remains safe across versions,
including commands copied from Agent Doctor. This is separate from the built-in
binary updater. The flag does not change PVE or PBS API connections you added
in Pulse. Keep your existing local S.M.A.R.T. and LXC filesystem settings and
permissions.

If an already-installed v5 `pulse-agent` follows its legacy automatic updater
path instead of the supported manual installer path, the first hop is performed
by the v5 updater. That hop verifies TLS by default, the SHA-256 checksum,
executable magic, size limits, and atomic replacement, but the newer v6
signature and `--self-test` checks apply only after the agent has landed on v6.
Use HTTPS or a trusted local network for that legacy migration. For
high-assurance environments, install the v6 `pulse-agent` through the signed
installer path instead of relying on a plain-HTTP first hop.

To disable auto-updates, set `PULSE_DISABLE_AUTO_UPDATE=true` (or pass
`--disable-auto-update`) on the `pulse-agent` process itself. The agent
installer (`agent-install.sh`) does not accept `--disable-auto-update`, and
setting the variable in the shell that runs the installer does not reach the
installed service. For an agent installed as a Linux systemd service, add a
drop-in with `sudo systemctl edit pulse-agent`:

```ini
[Service]
Environment="PULSE_DISABLE_AUTO_UPDATE=true"
```

Then apply it with `sudo systemctl daemon-reload` and
`sudo systemctl restart pulse-agent`.

## Remote Configuration (Agent Profiles, Pro/Business/Enterprise/legacy Pro+/Cloud)

Pro, Business, Enterprise, legacy Pro+, and Cloud can push centralized settings to agents via Agent Profiles.

Behavior:
- The agent fetches remote config on startup from `/api/agents/agent/{agent_id}/config`.
- Profile settings override local flags/env for supported keys.
- With the host module running, current agents refresh about once a minute.
  Host `interval`, `report_ip` and `disable_ceph` settings can apply live; other
  profile keys require a successful startup fetch. A refresh is not an
  all-module live reload, and a saved assignment is not applied-state proof.
- Removing an assignment does not undo settings already applied to a running
  process, revoke its token or stop monitoring. Keep incident recovery separate
  from profile rollout; do not restart or re-enrol solely to diagnose a reading.
- Command execution (`commandsEnabled`) is controlled per agent from the Infrastructure agent controls and can change live, subject to the agent's local command-authority ceiling (a `monitoring-only` install cannot be promoted remotely, including in the Docker module and Windows service runtimes). On a monitoring-only host, clicking a locked container **Update** pill or a disabled container **Start**, **Stop**, or **Restart** button opens the **Enable remote commands** dialog directly for non-read-only administrator or organization manager sessions with `settings:write` access (and **Enable remote commands** in **Settings → Infrastructure → Manage** opens it for non-read-only sessions with infrastructure access). Click **Generate command** (available with `settings:write`, matching `POST /api/agent-install-command`) to mint a host-scoped command-capable token, run the command on the host (use **View command** to inspect it first, and open **Self-signed HTTPS certificate?** if Pulse uses a custom CA), and wait for the dialog to detect the reconnect before clicking **Continue**. Least-privilege hosts route to **Open Agent Doctor** (when the session can read infrastructure settings) for a separate action-runner credential instead. Sessions without organization-settings write access (such as non-admin viewers or scoped API tokens without `settings:write`) keep locked **Update** pills and disabled container lifecycle controls passive and hide **Generate command** inside the dialog. In read-only sessions, container **Update** pills stay read-only status badges, container **Start**, **Stop**, and **Restart** controls are replaced by `—` in table rows and omitted from the resource detail drawer, and **Settings → Infrastructure → Manage** hides **Enable remote commands**.
- Remote config responses can be signed with `PULSE_AGENT_CONFIG_SIGNING_KEY` (base64 Ed25519 private key).
- To require signed payloads, set `PULSE_AGENT_CONFIG_SIGNATURE_REQUIRED=true` on Pulse and agents. With signature verification required, unsigned `commandsEnabled` overrides carried in report acknowledgements can disable command execution, but cannot enable it. Enabling commands requires a verified response from the signed remote configuration endpoint.
- If you use a custom signing key, set `PULSE_AGENT_CONFIG_PUBLIC_KEYS` on agents to trust the matching public key.

See [Centralized Agent Management](CENTRALIZED_MANAGEMENT.md) for supported keys and profile setup.

## Uninstall

Uninstall is a **destructive removal**, not a repair for missing readings,
authentication errors or duplicate agents. It interrupts agent monitoring and
can remove the saved identity, connection/runtime credentials and local agent
logs, as well as binaries, services, helper/runner state and platform boot
entries. Keep any needed evidence with the [bounded private log reader](#collect-agent-logs-safely)
before removal; never put credential files or full service configuration in a
report. Arrange independent monitoring where needed.

### Remove the whole agent

Use the installer from the **same trusted Pulse instance** on the affected
agent host. Download and inspect it using the preparation above; do not use
GitHub's top-level `install.sh`, which removes the Pulse server instead.
Uninstallation needs no new token: it uses saved connection and credential
state where available. Do not reinstall or re-enrol to supply missing state.

For Unix, the installer requires root. On a sudo host, run the privately
prepared script by its existing path (the example assumes it was prepared in
your current account):

```bash
sudo bash "$HOME/.config/pulse/agent-install.sh" --uninstall
```

On an appliance without sudo, use its authorised administrative shell and the
actual inspected script path. An explicit `--state-dir` authorises removal of
that directory; do not add it with a guessed path to force cleanup.

On Linux systemd, full removal also tears down the separately installed action
runner and typed helper. If only remediation should stop, use the runner-only
path below instead. Unix removal with a known Pulse URL and an existing
collector credential requires authenticated server confirmation before local
collector teardown. **Do not attempt removal if a collector credential remains
but the saved Pulse URL is missing.** The current Unix installer refuses before
stopping services or deleting local state. An older served or prepared script
may not have this refusal; do not rerun uninstall to test it. Keep the saved
identity, credentials and connection files; do not erase
them to force a local-only removal. Recover the original connection state or
provide `--url` for the **same trusted Pulse instance** to the inspected
installer, without a token on the command line. A different server or a new
token cannot confirm removal of the original record. Retry only after restoring
that connection; keep certificate verification enabled.

**If the uninstall stops because Pulse could not confirm it**, for example when
the machine was already removed in Pulse, the server is gone for good, or the
agent uses plain HTTP, finish it by hand:

1. In Pulse, open **Settings → Infrastructure** and remove the machine if it is
   still listed.
2. On the machine, run the `mv` command the uninstaller printed. It sets the
   saved token aside, usually
   `sudo mv /var/lib/pulse-agent/token /var/lib/pulse-agent/token.old`.
3. Run the uninstall again. It now removes only what is on this machine,
   including the token you set aside.

Credential-free Unix state can still be removed locally, but local cleanup is
not proof that Pulse removed a server record or revoked every credential.

For Windows, use the [privately prepared PowerShell installer](#windows-powershell-run-as-administrator)
in an Administrator session, not the Unix script. Use the same prepared
session, or set `$installerFile` to the already inspected private script path.
In a new session, first run
`Set-ExecutionPolicy -Scope Process -ExecutionPolicy Bypass -Force`, which
lets that session alone run the script:

```powershell
& $installerFile -Uninstall $true
```

Windows removes the service first, then requires Pulse to confirm removal of
the **exact saved agent ID** before erasing the binary or local state. It reuses
the saved credential and TLS settings; it does not select an agent by hostname.
If the server rejects the request, cannot be reached, or returns an unconfirmed
result, removal exits unsuccessfully and retains the binary, saved identity,
credentials and logs. **The service may already be removed; retained files do
not mean monitoring is still running.**

Keep that recovery material private. Check the original connection and exact
agent ID on the same Pulse instance before deciding on recovery; do not delete
the state, generate a new token or bypass TLS to force removal. A missing saved
URL or agent ID also refuses unregistration. When no saved connection,
credential or identity remains, repeated local cleanup is allowed, but cannot
confirm server-side revocation. An older served or prepared Windows script may
ignore a failed server notification and still erase local state; do not rerun
uninstall just to test which behaviour it has.

### Remove only the separate Linux action runner

For an opted-in Linux systemd runner, use the same inspected Unix installer:

```bash
sudo bash "$HOME/.config/pulse/agent-install.sh" --uninstall-action-runner
```

This standalone option leaves the collector installed and running. Do not
combine it with `--uninstall`, `--update` or `--enable-action-runner`. It stops
and disables the runner before revoking its separate credential. If revocation
cannot be confirmed, removal fails and retains the runner's local recovery
material; **stopped is not revoked**. Do not delete that material or bypass TLS
to turn the failure into a success. This option is not a replacement for
removing legacy collector command authority; see [Agent Security](AGENT_SECURITY.md).

### Check the actual result

Keep the exit status and relevant redacted error. A failure can leave a partial
result: full Unix removal can have removed the collector's server record before
a later runner-revocation failure, and Windows may have removed the service
before cleanup fails. Inspect the affected host's service manager and the
same-instance **Settings → Infrastructure** record before deciding on another
action. Do not infer complete removal from a disappearing row or installer
message, or assume that all saved state was erased. Retained-state warnings can
reflect intentional path protections; do not force removal with `rm -rf`, widen
authority or blindly repeat the operation. Keep remaining credential and
identity material private for safe recovery.

## Migration Notes

Use the unified installer (`install.sh`) for all new and existing deployments.

## Health Checks & Metrics

The agent exposes HTTP endpoints for health checks and Prometheus metrics on `127.0.0.1:9191` by default (loopback only; see `--health-addr` in the configuration table).

### Endpoints

| Endpoint | Description |
|----------|-------------|
| `/healthz` | Liveness probe - returns HTTP 200 (`ok`) if the agent health server is running |
| `/readyz` | Readiness probe - returns a JSON readiness snapshot with HTTP 200 when enabled modules are initialized, or HTTP 503 while not ready |
| `/status` | Runtime status snapshot - always returns HTTP 200 with the same JSON overall `ready` flag and per-module state, last error, and update time |
| `/metrics` | Prometheus metrics |

### Prometheus Metrics

| Metric | Type | Description |
|--------|------|-------------|
| `pulse_agent_info` | Gauge | Agent info with `version`, `host_enabled`, `docker_enabled`, and `kubernetes_enabled` labels |
| `pulse_agent_up` | Gauge | `1` when running, `0` when shutting down |
| `pulse_agent_module_enabled` | Gauge | `1` when a module is configured to run, `0` when disabled (`module` label) |
| `pulse_agent_module_ready` | Gauge | `1` when a configured module initialized successfully, `0` when not ready (`module` label) |
| `pulse_agent_destination_configured` | Gauge | `1` for each configured primary or observer report destination (`module`, `destination`, `role` labels) |
| `pulse_agent_destination_delivery_up` | Gauge | `1` if the last completed delivery attempt succeeded, `0` if it failed. No series for that module and destination until an attempt records a result (`module`, `destination`, `role` labels) |

**If readings look frozen:** A green `/readyz` tells you the agent initialised,
not that reports are still arriving. A delivery gauge of `1` has no age and
can stay green if no later attempt finishes. Compare the affected module and
destination with the readings on that Pulse server over the normal report
interval. Check **Machines** for host readings and **Docker** or **Kubernetes**
for their own reports. A recent **Last seen** after an outage can come from a
queued report. If platform polls or alert rules also seem stuck, use
[the monitoring progress checks](ALERTING.md#detect-an-outage-of-pulse-itself).

### Kubernetes Probes

The default listener binds to `127.0.0.1`, which kubelet probes cannot reach because they connect to the pod IP. Set `PULSE_HEALTH_ADDR=:9191` (or `--health-addr :9191`) on the agent container before using these probes. That exposes `/healthz`, `/readyz`, `/status`, and `/metrics` on all pod interfaces, so restrict access with a NetworkPolicy. The Helm chart sets this address from `agent.healthPort` for you.

```yaml
livenessProbe:
  httpGet:
    path: /healthz
    port: 9191
  initialDelaySeconds: 5
  periodSeconds: 10

readinessProbe:
  httpGet:
    path: /readyz
    port: 9191
  initialDelaySeconds: 5
  periodSeconds: 5
```

### Disable Health Server

Set `--health-addr=""` or `PULSE_HEALTH_ADDR=off` (`none` and `disabled` are also accepted) to disable the health/metrics server. Set `--health-addr :9191` when network Prometheus scraping is intentional.

## Troubleshooting

### Copied agent command fails before installation

A copied Unix install command runs `--preflight-only` before the private
token prompt. Passing preflight is **not installation** or accepted reporting.
Read the original error without rerunning. For a post-download URL error, see
[URL and executable checks](#agent-url-and-executable-checks).

- **Windows: `Could not establish trust relationship` while downloading
  `install.ps1`:** PowerShell stopped before the installer or its preflight ran.
  Have your administrator verify that the certificate covers the Pulse
  hostname in the command and fix the server's certificate chain or configure
  Windows to trust the verified chain on that machine. Do not bypass TLS
  validation or import a certificate just because the failing server presented
  it. Generating another token does not fix certificate trust.
- **`stty: command not found`, followed by a terminal-required message:** the
  command's environment cannot run the tool used to prepare the private prompt.
  A real terminal can still produce this error. It does not establish that the
  token is invalid, that the target platform cannot run an agent, or that an
  existing agent was removed.
- **A terminal-required or interrupted-input message without that error:**
  token entry did not complete safely. Keep it separate from an installer's
  later result; do not assume a missing tool from the terminal message alone.
- **`Safe-profile migration is unsupported on this platform`:** this concerns
  the Linux safe-profile migration path. `--safe-profile-inspect` is a
  standalone **read-only** action, not removal; `--uninstall` is a separate,
  destructive action. The inspection can produce this error on an unsupported
  platform such as QNAP. The error alone does not prove that removal ran. Do
  not combine those flags or request a broader-privilege fallback.

**Stop rather than bypass the private prompt.** Do not enable token echo, put a
secret in command arguments or an environment assignment, weaken TLS, generate
a replacement token or delete installed identity, connection files or logs.
For a planned first installation where the prompt is unavailable, the
[private-file installation](#private-file-installation-linux-macos-and-nas)
uses a private editor and `--token-file`, with the same download trust and
collector choices. It is not an instruction to repeat a failed recovery attempt.

For an existing unavailable or outdated agent, retain that original failure
separately and use [reporting checks](#agent-lookup-returns-http-401-or-403) or
[update guidance](#auto-update). If removal was intentional, read its
[state-preservation and result checks](#uninstall) before another action. A
failed new command does not establish the cause of the earlier outage or
automatic-update failure.

When reporting a command failure, share only the original failure stage and
manually redacted error. If the action is consequential, name only the flag
already used (`--safe-profile-inspect` or `--uninstall`), or say **unknown**.
Do not post the full copied command, a token, its file contents or service
configuration, and do not repeat installation or removal to complete a report.

### Collect agent logs safely

Prefer existing observations from the original failure. On a **Linux systemd
agent host**, use this bounded Bash reader with an account already authorised
to read that journal. Run it on the affected agent host, not the Pulse server
or a different Proxmox node; use the actual service name and original time
window if they differ from the example. This reads logs only: it does not
contact Pulse, a container runtime or a guest agent.

```bash
(
umask 077
for tool in timeout bash head mktemp wc rm cat; do
  command -v "$tool" >/dev/null 2>&1 || {
    printf 'Agent log read unavailable: required tool %s is missing; no unbounded fallback.\n' "$tool" >&2
    exit 1
  }
done
if ! agent_log_file=$(mktemp "${TMPDIR:-/tmp}/pulse-log.XXXXXX" 2>/dev/null); then
  printf 'Agent log read unavailable: private temporary file could not be created.\n' >&2
  exit 1
fi
trap 'rm -- "$agent_log_file"' EXIT
if timeout --signal=KILL 8s bash -o pipefail > "$agent_log_file" 2>/dev/null <<'PULSE_LOG_READ'
journalctl -u pulse-agent.service --since '15 minutes ago' --lines 200 --no-pager --output=cat 2>&1 | head -c 262145
PULSE_LOG_READ
then
  if ! agent_log_bytes=$(wc -c < "$agent_log_file" 2>/dev/null); then
    printf 'Agent log read unavailable: excerpt size could not be checked.\n' >&2
    exit 1
  fi
  if [ "$agent_log_bytes" -gt 262144 ]; then
    printf 'Agent log read unavailable: excerpt exceeds 256 KiB; no partial excerpt shown.\n' >&2
    exit 1
  fi
  cat -- "$agent_log_file"
else
  agent_log_status=$?
  printf 'Agent log read unavailable (exit %s); no partial excerpt shown.\n' "$agent_log_status" >&2
  exit "$agent_log_status"
fi
)
```

This requires **GNU `timeout`** and the listed local utilities, reads at most
200 records from the default 15-minute window, and limits the excerpt to
**256 KiB**: a record limit alone does not bound bytes. The eight-second hard
deadline kills only the read-only collection group, including the reader and
byte limiter, not the agent. A failed, oversized or timed-out read is
unavailable, not an empty search; partial output is withheld. Stop if a
utility, service journal or existing access is
unavailable; do not follow the journal indefinitely, remove the deadline or
broaden permissions to collect it. A successful empty read is inconclusive:
the event may be outside the window or absent at the configured log level.
Do not restart, re-enrol or enable debug logging just to obtain an entry.

Both streams are buffered in an owner-only temporary file, capped at 256 KiB
plus one overflow-detection byte and removed when the subshell exits. If the
shell is forcibly interrupted, a private `pulse-log.*` file may remain in its
temporary directory; remove that exact file locally, not saved agent state.

The excerpt is **not sanitised**. Review it locally before searching for the
relevant error or sharing a manually redacted timestamp and failure stage.
Tokens, cookies, URLs, private names or addresses can appear in errors; do not
post the full excerpt, service environment, connection files or saved identity.
A log message does not prove fresh readings, successful updates or delivery.

For a container agent or a non-systemd host, use the existing deployment's log
source instead; this journal recipe does not apply. Keep its read bounded and
private, and report evidence as unavailable if safe collection is not possible.
TrueNAS SCALE runs the agent under systemd but sends its output to a file, so
this recipe does not show the agent's messages there. [Check Status](#check-status)
lists the log file for each platform.
QNAP and Unraid log locations are described in the
[space troubleshooting section](#installer-fails-with-not-enough-free-disk-space).

### Agent lookup returns HTTP 401 or 403

At `/api/agents/agent/lookup`, Pulse authenticates the request **before**
searching for the host. **HTTP 401** is an authentication rejection;
**HTTP 403** with `missing_scope` means the authenticated token lacks
`agent:report`. An authenticated lookup can return **HTTP 404** when no matching
host exists. A 401 alone does not identify a mistyped, expired or revoked token,
the wrong Pulse instance, or an upstream authentication layer.

The silent token prompt only keeps the secret out of the copied command and
shell history; it does not change reporting permissions. The normal
**Settings → Infrastructure → Install on a host** flow issues a monitoring
token. It does not use `--enroll`; the separate cluster deployment flow exchanges
a bootstrap token for a runtime token. Do not substitute a bootstrap token or
assume an enrolment-specific correction applies to a normal host installation.

Use the [bounded agent log reader](#collect-agent-logs-safely) on the affected
agent host, or inspect an already retained excerpt privately. Distinguish:

- `remote_config_client` reporting a lookup failure: this concerns configuration
  retrieval and does not establish whether ordinary host reports were accepted.
- **Pulse rejected this agent's API token** from host reporting: keep its HTTP
  status and redacted error, separately from the lookup failure.

If both lookup and host reporting return 401, this is not a lookup-only failure.
An older host log's restore/upgrade explanation is generic, not an established
cause for that installation. If you already tried reinstalling, do not repeat it
to collect evidence; check the intended token record below first. A 401 alone
does not require a replacement credential, and a 403 is not a reason to disable
host monitoring or enable command execution. Ordinary reporting can recover with
the same credential after the endpoint's access is restored.

A running local service or successful-looking installer output does not prove
that Pulse accepted a fresh report. No host-report error in the selected log
window is inconclusive, not proof of successful reporting. Do not restart,
re-enrol, delete identity or enable debug logging to manufacture that evidence.

In your signed-in administrator session on the **same Pulse instance** the
agent targets, open **Settings → Security → API Access** (`/settings/security/api`) in the Security group. Check
whether the intended token is listed, its **Created** time, **Last used** value
and **Scopes**, without revealing or copying its secret. A missing record and a
listed record with `Never` are different observations; neither proves that the
service is presenting the same token. Last-used metadata is not a token-use
audit and does not identify which consumer authenticated. These observations
do not prove that the running service is using that record.

**If the listed record has only Docker reporting:** `docker:report` permits
Docker/Podman telemetry, not the host module's lookup or OS, CPU and disk
reports. A normal host needs **Agent reporting** (`agent:report`) and
**Agent config fetch** (`agent:config:read`). Command execution and administrator
scope are not required. Once authentication succeeds, a missing reporting scope
returns 403 with `missing_scope`; Docker-only scope does not explain an earlier
401 or prove which credential the service presented.

The **Infrastructure → Install on a host → Generate token** flow includes both
host scopes automatically. **API Access → Create token** allows a manually
selected scope set. If the intended host record is Docker-only, retain which
screen generated it before choosing a repair; do not generate another token,
broaden its permissions, reinstall or probe the agent just to distinguish the
two flows. Inventory presence and `Never` alone establish neither successful
credential hand-off nor accepted reporting.

**If the intended record is absent:** separate server registration from the
agent's credential hand-off before another installation. On that same instance,
open **Settings → Infrastructure → Install on a host**, give one new install
token a distinct name and choose **Generate token**. Leave command execution
disabled for a monitoring-only host. Before running any install command, reopen
**Settings → Security → API Access** (`/settings/security/api`) and refresh the page: does that named record appear
and remain? Generating the record alone does not change the Pi or any other
agent's saved credential.

If the new record is missing or disappears, stop there; do not generate more
tokens, rerun the installer or restart Pulse to test it. Report only whether
generation showed an error and whether the named record appeared after the page
refresh, with any error manually redacted. If it remains, that establishes
current registration, not persistence across a server restart, successful
credential hand-off or accepted host reports. Retain the existing installation
while those remaining distinctions are investigated. A listed record with
`Never` is not, by itself, a reason to mint a replacement.

#### Token-file format is not shell syntax

If the intended record exists with the host scopes but lookup and reporting
still return 401, keep credential selection separate from file contents.
`--token-file` names a file; it does not establish which credential reached
Pulse. An environment or explicit-token override is a separate possibility,
not a diagnosis from `Never`.

The agent trims whitespace at the beginning and end of a token file. It does
**not** interpret shell syntax, strip quotes or extract a value from an
assignment. These file forms therefore mean different things:

| File form | What the agent reads |
| --- | --- |
| Bare token, possibly followed by a newline | The token value; this does not prove it matches the intended record or Pulse instance. |
| Token surrounded by single or double quotes | The quotes remain part of the credential. |
| Assignment prefix such as `PULSE_TOKEN=` or `export` | The prefix remains part of the credential; this is not an environment-file parser. |
| Duplicated or missing characters, or whitespace inside a bare value | These change the credential; trimming the file's ends does not repair them. |
| Unknown | The format and cause remain unknown; no new installation is needed to complete a report. |

Quotes or a prefix can cause rejection even when the intended record has the
right scopes. A rejected credential can leave that record showing `Never`;
this does not identify the cause of a particular installation's failure.

**Bare does not mean intact.** For a token from the current **Infrastructure →
Install on a host** generator, privately check the 64-character lowercase
hexadecimal shape described in [private-file installation](#private-file-installation-linux-macos-and-nas).

A matching token hint confirms only the visible ends, not the whole token.
The inventory's **Hint** shows only the first six and last four characters:
duplicated or changed middle characters can leave both ends matching.
Pulse authenticates the whole token: duplicated or missing characters in the
middle can still cause rejection. Finding such a difference does not establish
which step introduced the error. Even an intact shape and matching hint
do not prove full equality, the intended Pulse instance or accepted reporting.

Legacy token formats remain supported; do not replace a token merely because
its length or format differs from a newly generated one. Do not apply this
shape check to other token families or rotate a working credential because it
looks different.

Use how the file was saved or an existing private observation. If you cannot
safely tell, say **unknown**. If asked, report only **bare**, **quoted**,
**prefixed** or **unknown**, not the value, length, hint, screenshot or file.
Do not print, source, upload or edit the installed token file, restart the
service, generate a replacement or reinstall merely to classify it. A bare
value still leaves credential selection, server record and instance matching
to investigate; it is not proof of accepted reporting.

If asked about the inventory, report only whether the record exists and the
relevant metadata; do not share the token or its hint. Keep service environments,
token files and connection files private; do not paste a credential into a
command, URL or issue. Do not grant administrator scope, change Proxmox
permissions or disable authentication/TLS to test a guess.

If reporting this problem, say whether the existing error is lookup-only or
also affects host reporting, and share only the failure stage, HTTP status and
manually redacted error line. Keep the installation and saved credentials
unchanged until the failing stage is understood; a 401 is not itself a reason
to reinstall or rotate every token.

### pfSense service disabled after a major upgrade

Pulse installs two service files on pfSense: the FreeBSD rc.d service at
`/usr/local/etc/rc.d/pulse-agent` and an executable
`/usr/local/etc/rc.d/pulse_agent.sh` boot wrapper. pfSense only runs custom
scripts from that directory at boot when their filename ends in `.sh`.

If both files still exist after a pfSense upgrade, run the following as root to
restore the enable flag, permissions and running service:

```sh
sysrc pulse_agent_enable=YES
chmod 755 /usr/local/etc/rc.d/pulse-agent /usr/local/etc/rc.d/pulse_agent.sh
service pulse-agent start
service pulse-agent status
```

If either file is missing, copy the current command from **Settings →
Infrastructure → Install on a host** and run it again on the same firewall. Do
not uninstall the existing agent first. The installer repairs the rc.d service,
enable flag and pfSense boot wrapper in place and reuses saved connection and
agent identity state when it is still present.

### Unraid boot setup refused before stopping the agent

On Unraid, the agent installer validates `/boot/config/go` in a read-only
preflight check before stopping any running `pulse-agent` process or watchdog.
If preflight rejects `/boot/config/go`, the installer exits with the live agent
still running and without leaving a new `/boot/config/go.pulse-setup.*` staging
directory behind.

The refusal message names the specific non-secret reason so you can reconcile
`/boot/config/go` before retrying, including:

- A custom, compound, or unrecognized Pulse Agent entry (printing the expected
  `bash <wrapper> >> /var/log/pulse-agent.log 2>&1 &` launch line), or an entry
  inside a compound, quoted, or continued shell block or with a bash syntax
  error.
- A previous `/boot/config/go.pulse-setup.*` or `/boot/config/go.pulse-removal.*`
  directory left from an earlier incomplete setup or removal.
- A missing trailing newline, a non-regular or unowned boot file, or a file over
  the 1 MiB safety limit.

Reconcile `/boot/config/go` privately and re-run the installer rather than
deleting `/boot/config/go` or uninstalling the agent first. If an update fails
later while writing `/boot/config/go`, the installer reports the failure reason
and preserves agent recovery files and any `go.pulse-setup.*` staging directory
for inspection without attempting an automatic restart.

### QNAP agent does not start after a reboot

The installer adds the agent to the NAS's `autorun.sh`, but QNAP only runs that
file when you allow it. In the QNAP **Control Panel > Hardware > General**, turn
on **Run user defined startup processes (autorun.sh)**. If the installer said
`Could not configure autorun.sh automatically`, the agent runs only until the
next reboot, and you need to add the startup entry it describes yourself.

### Installer Fails With "Not enough free disk space"

The installer checks space for both the staged download and installed binary
before downloading. If both paths share a filesystem, it requires room for
both copies there; moving staging cannot fix a full installation filesystem.
Keep the paths and available/required sizes from the error, rather than assuming
that every NAS installs to `/usr/local/bin`.

On **QNAP QTS/QuTS hero**, the current installer selects a writable data volume
and installs under `<data-volume>/.pulse-agent`. When `TMPDIR` is unset, it also
tries to stage under that directory, avoiding the small RAM-backed root. An
existing `TMPDIR` overrides this staging default. If no writable data volume is
available, stop and check the volume's mount, health and access locally; do not
force installation onto the root filesystem or change shared-folder permissions.

Only when the error identifies staging as the constrained path, choose an
existing writable data volume with enough space. This example uses
`/share/CACHEDEV1_DATA`; replace it with the actual mounted volume. It creates
a new private staging directory and runs the already downloaded and inspected
installer from the private-file preparation above, keeping the same token file
and collector options:

```bash
(
set -eu
umask 077
data_volume=/share/CACHEDEV1_DATA
if [ ! -d "$data_volume" ] || [ ! -w "$data_volume" ]; then
  printf 'Selected data volume is unavailable or not writable; stop.\n' >&2
  exit 1
fi
staging_dir="$(mktemp -d "$data_volume/pulse-agent-stage.XXXXXX")"
# Remove only this new directory, and only if the installer left it empty.
trap 'rmdir "$staging_dir" 2>/dev/null || true' EXIT
TMPDIR="$staging_dir" bash "$HOME/.config/pulse/agent-install.sh" \
  --url https://pulse.example.com \
  --token-file "$HOME/.config/pulse/agent-token"
)
```

Add the same collector options used for this agent, if any. `TMPDIR` affects
this invocation only; it does not move the installed binary, saved identity or
logs. If preparation or the installer fails, stop rather than loop, uninstall
or delete state. Unexpected files left in the staging directory are preserved
for local inspection, not recursively removed.

On QNAP the agent's rotating log is written to the data volume
(`<data-volume>/.pulse-agent/logs/pulse-agent.log`); on Unraid it is written to
`/var/log/pulse-agent/pulse-agent.log` with size-capped rotation. If an older
`/var/log/pulse-agent.log` is large, check whether it is still growing and which
installed agent writes it. Preserve a bounded redacted excerpt and, when needed,
a private copy on a healthy data volume before planned log maintenance. Do not
delete or truncate a live log, remove `.pulse-agent` or re-enrol an agent as a
diagnostic fix. A newer installer does not establish that high CPU or an existing
space problem is resolved; verify fresh reporting, free space and log growth
after any planned repair. Keep log contents, connection files and tokens private.

### Agent Not Updating

Keep the server's update target, the agent's last reported version and the
result of an update attempt separate. Updating Pulse does not prove an agent
updated; a stale report does not establish what is running now. Read the
[existing version and Last seen displays](TROUBLESHOOTING.md#find-the-running-server-and-agent-versions)
and **Agent Doctor** for the affected host. Unknown is valid; do not restart
or repeat an update to fill the gap.

1. **Before download:** distinguish an offline or stale agent, an intentional
   auto-update opt-out, and an authentication or saved-connection error. Use
   existing Doctor findings and the [bounded agent log reader](#collect-agent-logs-safely).
   A missing update entry is not proof of success. For a rejected report, use
   [reporting checks](#agent-lookup-returns-http-401-or-403); do not replace a
   token, delete connection state or re-enrol the host just to test it.
2. **Download, validation or helper staging:** keep the original failure stage
   and exact redacted error. A successful checksum, signature or self-test
   does not establish activation. For example, the typed helper's
   `signed artifact is not the requested pulse-agent version` error is a
   later version-validation rejection, not a signature-verification failure.
   Keep the requested and reported candidate versions, including any `v`
   prefix, only if already available. Do not bypass signature checks, relax
   permissions or replace the helper manually to force acceptance.
   On Windows, `failed to sync staged binary` with a file-in-use error means
   the updater could not access its staged file. The message does not identify
   which process held it. Keep the time and redacted error without disabling
   endpoint protection. Current Windows agents flush the downloaded binary
   through its original writable handle before closing rather than reopening it
   for write after identity and self-tests, while still refusing replacement if
   flushing fails.
   On Windows, `downloaded executable --version failed` with `Access is denied`
   means Windows refused to launch the downloaded binary for the version
   check, before the updater replaced the service executable. Older agents
   can report a `pulse-agent-*.tmp` path. Agents that stage a
   `pulse-agent-*.exe` file retry some launch failures briefly. A persistent
   denial still stops the update. The message does not identify the process
   or policy responsible. Keep endpoint protection and TLS verification
   enabled. To update that host in place while keeping its saved agent ID and
   hostname, run the Windows update command from **Settings → Infrastructure → Agent Doctor** (which uses
   `install.ps1` to prepare a `.exe` binary before replacing the service). The
   command carries the token Agent Doctor provides rather than the saved one,
   so generate one first if Agent Doctor asks for it. If
   Pulse uses a verified private or self-signed HTTPS certificate, trust it in
   the Windows **Local Machine** Trusted Root Certification Authorities store
   rather than only the current user's store, because the Pulse agent runs as a
   Windows service.
3. **Activation, restart or rollback:** an accepted download or staged artifact
   is not a completed update. Preserve the original result and any rollback
   error, then compare fresh reporting from that same host with the intended
   version. A healthy Doctor view after a manual update does not prove future
   automatic updates work. Do not repeat the attempt while its result or
   installed state is uncertain.

**Pulse cannot get the agent from GitHub:** follow
[Agents on a different platform from the Pulse server](#agents-on-a-different-platform-from-the-pulse-server).

If a copied manual command failed to download the installer, or stopped at
preflight or its private prompt, use
[command preparation checks](#copied-agent-command-fails-before-installation).
That is a separate failure from the automatic updater; passing preflight is
not installation. Do not substitute the public GitHub server installer or
change the installed privilege profile to get past an agent-update error.

If the error remains, add the original stage, redacted error and known versions
to the [existing report or help thread](TROUBLESHOOTING.md#-getting-help),
including recovery already performed. Keep tokens, full copied commands,
connection files and service environments private. No new update, Diagnostics
run or full configuration export is required to ask for help.

### Agents on a different platform from the Pulse server

A server installed on Linux carries the agent for its own platform only. For Pulse Pro
this starts with v6.13.0: earlier Pro downloads include every agent. The server
fetches agents for other platforms from the matching GitHub release when they are
needed. If it cannot reach GitHub, the installer and the agent's log say that the
Pulse server has no usable copy of the agent.

Either let the server reach `github.com` and
`release-assets.githubusercontent.com`, or add the other agents from the complete
archive. On a computer with internet access, download
`pulse-vX.Y.Z.tar.gz` and its `.sshsig` file from the release that matches your
server's version and copy both to the server. Verify the archive with the `ssh-keygen`
check that the [install guide](INSTALL.md#2-bare-metal--systemd) uses for `install.sh`.
Then run:

```bash
sudo tar -xzf pulse-vX.Y.Z.tar.gz -C /opt/pulse --no-same-owner --wildcards './bin/pulse-agent-*'
sudo chown -R pulse:pulse /opt/pulse/bin
```

This adds the agents for every platform and leaves the server as it is, so it is
also the way to do this on Pulse Pro. The second command
keeps the files writable for the `pulse` service user, which installs later server
updates. Repeat both commands after each server update.

A Community server can also be installed or updated from the same archive, with
the server installer of that release. This adds the agents too. Do not use it on
Pulse Pro, because the archive holds the Community server:

```bash
sudo bash install.sh --archive ./pulse-vX.Y.Z.tar.gz
```

The complete archive is about 400 MB. An update from it needs about 2 GB of free
disk space, and the installer checks this before it stops Pulse.

Docker images include the agents for every platform.

### ARMv6 agent repeatedly downloads an update

An older ARMv6 agent can request an ARMv7 update. On ARMv6 hardware its self-test
refuses the downloaded program and leaves the existing executable installed,
so the same failed download can recur. That older updater cannot repair its
own target selection. On a more capable CPU the ARMv7 program may run, so a
successful update alone does not establish the installed build's target.

Use the canonical agent installer on the affected host after the trusted Pulse
server carries corrected agent artifacts. Download and inspect that server's
current `/install.sh` using the
[HTTPS preparation above](#private-file-installation-linux-macos-and-nas).
Keep the installed connection state and agent ID. No new token or enrolment is
needed. For a standard Linux installation using `/var/lib/pulse-agent`:

```bash
sudo bash "$HOME/.config/pulse/agent-install.sh" --update --state-dir /var/lib/pulse-agent --preflight-only
```

Check that preflight reports `linux-armv6` on an `armv6l` host. If it succeeds
and a brief monitoring interruption is acceptable, apply with the same saved
state directory:

```bash
sudo bash "$HOME/.config/pulse/agent-install.sh" --update --state-dir /var/lib/pulse-agent
```

Use the actual existing state directory in both commands for a custom install.
Do not substitute an empty directory, uninstall, replace the saved token or
copy a binary by hand. `--update` recovers that installation's connection,
identity, collectors and privilege profile; the installer selects the target
from the local host. A shared token or matching hostname does not identify a
CPU or an installed executable. Preflight is not installation. Check the
installer result, installed executable version and fresh reporting from that
same host before treating recovery as complete. If the result is uncertain,
preserve the redacted error and reconcile local state before retrying.

### Updating the typed helper

**Automatic agent updates replace the collector only.** They do not replace or
restart `pulse-agent-helper`. A successful collector update, including a fresh
version in Agent Doctor, does not establish the helper's release version. The
helper is shipped with Pulse, not on a separate release schedule, but its
installation is managed separately by the agent installer.

The helper's health check confirms the requested protocol, not release-version
parity or support for every collector operation. The helper currently has no
`--version` option. Do not infer its version from `pulse-agent --version`, or
treat a healthy older helper as a monitoring failure solely because the
collector updated. Existing LXC or SMART readings remain separate evidence.

For a **planned helper update on a standard Linux systemd host**:

1. Update the trusted Pulse instance first. On the **affected agent host**,
   download and inspect its current `/install.sh` using the
   [HTTPS preparation above](#private-file-installation-linux-macos-and-nas).
   Keep any previous installer separately; do not execute a temporary failed
   download or overwrite an existing copy blindly. No new token is needed for
   an update using saved connection state. Do not substitute GitHub's top-level
   `install.sh`, which updates the Pulse server instead.
2. Run preflight with that inspected agent installer, then apply only if it
   succeeds and the host is ready for a brief monitoring interruption:

   ```bash
   sudo bash "$HOME/.config/pulse/agent-install.sh" --preflight-only --update
   ```

   ```bash
   sudo bash "$HOME/.config/pulse/agent-install.sh" --update
   ```

   `--update` recovers the saved connection, identity, collectors and existing
   least-privilege/typed-helper profile; it does not require those profile flags
   again. The installer verifies the collector and helper downloads, replaces
   their binaries, checks the helper's effective isolated unit and socket, and
   restarts the helper. Preflight is not installation or proof of recovery.
3. Check the install result and fresh reporting from that same host, including
   any LXC or SMART readings you rely on. Collector success alone still does
   not prove the helper was replaced. If the helper release must be established,
   compare its installed file's SHA-256 with the matching architecture's helper
   entry in that release's verified `checksums.txt`; a file digest does not
   establish which executable a pre-existing process is running.

Do not uninstall, re-enrol, copy a helper binary by hand, remove
`PrivateNetwork`, add sudo grants or change the collector's service user to
force an update. If preflight or installation fails, retain its existing
redacted error and reconcile installed state before another attempt. Never
publish tokens, connection files or full service configuration. This procedure
is a deliberate maintenance operation, not a diagnostic retest request for a
healthy host.

### Duplicate Agents

**After you gave an agent another API token by hand**, the same Docker host or
Kubernetes cluster can appear twice while the old token still works. Revoke the
old token in **Settings → Security → API Access**. Pulse then moves the agent back
to its earlier record, for a cluster the next time Pulse restarts. Reinstalling
with the command from Pulse needs no such step for a Docker host.

Cloning an installed agent can copy its saved identity and credentials. Different
hostnames, MAC addresses or IPs do not make those agents distinct in Pulse.
Identity selection is:

1. An explicit `--agent-id` argument (which overrides `PULSE_AGENT_ID`).
2. `PULSE_AGENT_ID` when no explicit argument is supplied.
3. The saved `agent-id` file, when no override is set.
4. The machine-derived ID, with hostname as a fallback, when no saved ID exists.

First compare the affected hosts in **Agent Doctor**. Inspect the identity file
locally: the default Linux path is `/var/lib/pulse-agent/agent-id`; `--state-dir`
changes that directory and `--agent-id-file` or `PULSE_AGENT_ID_FILE` can select
another file. Do not upload `connection.env`, token files or whole service and
environment dumps; older installations can contain credentials there.

**Do not delete `/etc/machine-id`, agent state or Pulse history to repair a
duplicate.** A saved agent ID survives an OS machine-ID change, and changing the
OS identity affects more than Pulse. Prepare OS identities when provisioning a
clone, using the distribution's instructions, not during live Pulse diagnosis.

For a confirmed duplicate, keep the original host unchanged and choose one
stable, unique override for the clone. Persist it in the configuration that
actually starts that agent, rather than launching a second agent process:

- **Systemd, without an existing `--agent-id` argument**: use
  `sudo systemctl edit pulse-agent.service` and add the following drop-in,
  replacing the example ID with the clone's unique ID:

  ```ini
  [Service]
  Environment="PULSE_AGENT_ID=vm-clone-02"
  ```

  Then restart only that agent with `sudo systemctl restart pulse-agent.service`.
  If its managed launch command already supplies `--agent-id`, change that
  existing override instead: the argument wins over the environment variable.
- **Docker Compose**: set `PULSE_AGENT_ID` for the clone's agent service, keeping
  its existing volumes, collector options and token-file configuration. An
  existing `--agent-id` in `command` takes precedence; update it instead if set.

Keep the override across restarts and upgrades. After restart, verify that both
hosts report fresh, distinct IDs in Agent Doctor and that each row's metrics
belong to the correct host. Changing an ID does not split or recover historical
data already combined under the old ID. If authentication or reporting fails,
keep the bounded, redacted error for diagnosis; do not delete tokens, re-enrol
blindly or remove the original host's record.

### Permission Denied (Docker)

Check the account that actually runs the agent, not your interactive `$USER`.
For a systemd installation, these read-only checks show the service account and
the default socket's ownership; they do not print service environments or tokens:

```bash
systemctl show pulse-agent.service --property=User --property=Group --property=SupplementaryGroups
ls -l /var/run/docker.sock
```

A blank systemd `User` means the service runs as root. Adding your login user to
the `docker` group does not change a different agent service account. Access to
a rootful Docker socket, including membership of its `docker` group, is
root-equivalent; do not make the socket world-writable or expose the daemon over
unauthenticated TCP to clear an error.

Use the [supported collector profile](AGENT_SECURITY.md#safe-profile-support-and-qualification-matrix)
for that service account. The least-privilege profile intentionally limits a
rootful runtime to typed-helper summary inventory; full collection needs a
collector-owned rootless socket or an explicitly chosen full-telemetry profile.
Keep that distinction when diagnosing missing statistics, Swarm data or actions:
summary-only collection is not a socket-permission defect.

### Docker visible in one LXC but missing in another

Proxmox-side discovery uses the **owning node's** connected command-capable
agent, not the agent on whichever node hosts Pulse. That agent must be linked to
the node on that connection; an agent that only shares the node's name is never
used, because another connection can have a node of the same name. Guests on a
node with no linked agent are skipped and the server logs why once. If Pulse
could not match the agent itself, [link it to the node](API.md#agent-linking-admin).
Check **Discover Docker in
LXC guests** in Settings → System → General and any configured
`PULSE_PROXMOX_GUEST_DOCKER_INVENTORY_VMIDS` allowlist. Collection skips stopped
guests and guests already linked to an online guest-local agent. In the latter
case, check that guest agent's Docker monitoring instead.

If the owning node says **Remote control blocked**, first check its
[command channel](#commands-enabled-but-remote-control-blocked). A successful
root `pct exec` check does not establish that Pulse can reach that node's agent;
do not repeat the guest probe when those results are already known.

The host-side path requires the guest's `docker` executable and
`/var/run/docker.sock` in the root `pct exec` context. A working Docker CLI in a
user's login session does not prove that this context can reach the daemon;
rootless or non-default sockets may need guest-local agent monitoring. Different
Debian or Docker versions alone do not establish the cause.

If the Proxmox node and guest are healthy, run this **once** on the owning node
as root, replacing `123` with the affected LXC's VMID:

```bash
timeout --kill-after=2s 15s pct exec 123 -- sh -c '
  command -v docker || exit
  if test -S /var/run/docker.sock; then
    printf "default_socket=present\n"
  else
    printf "default_socket=absent\n"
  fi
  docker version --format "server={{.Server.Version}}" || exit
  docker ps -a --format "{{.State}}"
'
```

This checks guest entry, the default socket, daemon access and container listing
without printing container names, images, environment values or credentials.
`default_socket=absent` explains why the host-side probe skips that guest even if
another Docker context works. A CLI/daemon error is different from a successful
empty list. If these checks pass but Pulse still omits the guest, keep the
bounded error from the existing collection logs and whether the working and
missing guests share the same PVE node; do not enable debug logging for the whole
server just to collect this distinction.

Exit `124` means the check timed out; stop rather than loop or restart the host.
Review output before posting and redact any private endpoint in an error. Do not
change LXC privilege, `keyctl`, socket permissions or Docker versions merely to
test a guess.

### Oversized Docker or Podman reports

Pulse enforces a shared report size limit of **2 MiB** encoded HTTP body or
**10 MiB** decoded JSON on Docker and Podman reports (logging an early warning
at 80% of either ceiling). If a host's report exceeds that limit, the agent
automatically trims oversized free-form metadata (labels, driver options, and
environment variables) in progressive steps (objects over **32 KiB**, then
**4 KiB**, then all free-form metadata). If the report still exceeds the limit,
the agent sheds container port and mount attachments (containers with more than
**64** attachments, then all ports and mounts) so container state, health, and
metrics continue delivering.

If a destination still rejects a report with HTTP **413** (`report exceeds the
size the destination accepts`), the agent logs the refusal and drops that report
without buffering or replaying it so one oversized host cannot stall telemetry
behind it.

### Commands enabled but remote control blocked

**Remote control blocked** means the agent reports commands enabled, but Pulse
has no admitted command channel connected for it. Agent Doctor's
`commands command-capable · credential grants exec` line describes the reported
local command ceiling and credential scope, not a connected session. A fresh
monitoring report or **Automatic updates ready** also does not prove that this
separate WebSocket channel is working. Changing Proxmox API permissions cannot
repair a Pulse command-channel connection.

Before treating this as a connection failure, read the existing **Privilege**
and **Action runner** lines. `root` is the collector's OS user; `commands legacy`
is a compatibility profile, not proof that commands are enabled. A
`monitoring credential` cannot authenticate the legacy command channel.
`Credential not issued` or `Runner not connected` concerns the separate typed
runner, not collector health; an absent runner alone does not exclude an
authorised legacy command connection. Use the
[workload-update authority guidance](DOCKER.md#command-agent-is-not-connected)
to distinguish these cases without widening a token or converting the collector.
Keep an intentionally monitoring-only installation unchanged. Choosing an
execution-capable installation is a separate trust decision, not a connection
test; remember whether that choice was made, or say it is unknown.

For a systemd agent, inspect the recent journal **locally on the affected node**
with the [bounded agent log reader](#collect-agent-logs-safely) only when an
authorised command connection was intended and its failure stage is still
unknown. Do not collect more logs just to confirm the known monitoring scope.

Look for **Connected and registered with Pulse command server**, or
**WebSocket connection failed repeatedly, reconnecting** and its error. A
`dial websocket` error is a connection/handshake failure; `registration failed`
means registration was attempted but not accepted. Scope alone does not prove
that the credential's host/agent binding was admitted. No matching entry is
inconclusive: initial retries may be debug-only; do not restart the host or
enable server-wide debug logging to manufacture an error.

If the host was already reinstalled with commands enabled and still logs
`registration failed` (`agent token not authorized for command execution`), an
older unexpired token is likely still bound to the same agent ID under
exclusive token ownership. Reinstalling again only mints another token and
repeats the refusal. Check the Pulse server log for the `Agent exec token
refused` warning, which lists the conflicting token IDs and names
(`bound_by_token_ids` and `bound_by_token_names`, never raw tokens). Then open
**Settings → Security → API Access** and revoke the superseded token while
leaving the newest active token in place so the running agent is admitted on
its next reconnect.

If reporting the problem, share only the failure stage and redacted error
reason (or say no command-channel entry is visible), not the full journal or
service configuration. Omit tokens, cookies, URLs, hostnames, addresses and
agent/token IDs. Keep saved identity and credentials intact while distinguishing
connection failures from admission failures; do not delete state, loosen TLS
verification or broaden permissions to force a connection. Guest-local Docker
monitoring with commands disabled remains an alternative to host-side discovery.

### Check Status
```bash
# Linux
systemctl status pulse-agent

# macOS (without sudo the agent is not listed)
sudo launchctl list | grep pulse
```

```powershell
# Windows
Get-Service PulseAgent
```

On macOS, OpenRC, SysV init and Synology DSM 6 the agent logs to
`/var/log/pulse-agent.log`. On Windows it logs to
`%ProgramData%\Pulse\pulse-agent.log`, on TrueNAS to
`/data/pulse-agent/logs/pulse-agent.log`, and on pfSense, OPNsense and other
FreeBSD systems to `/var/lib/pulse-agent/logs/pulse-agent.log`.

### Docker Swarm Not Detected

If your Docker Swarm cluster isn't being detected:

1. **Check runtime detection**: Pulse disables Swarm for Podman. Look locally
   for "Podman runtime detected" in the existing excerpt from the
   [bounded agent log reader](#collect-agent-logs-safely). An empty search does
   not establish that Docker was detected or that Swarm collection succeeded.

2. **Force Docker runtime**: If auto-detection is incorrect:
   ```bash
   --docker-runtime docker
   # Or set environment variable
   PULSE_DOCKER_RUNTIME=docker
   ```

3. **Check Docker info**: Verify Swarm is active on the host:
   ```bash
   docker info | grep -i swarm
   # Should show "Swarm: active"
   ```

4. **Check the service account and collector profile**: follow
   [Permission Denied (Docker)](#permission-denied-docker). A rootful
   typed-helper summary does not include Swarm inventory; granting broader
   socket access is a security decision, not a routine permission repair.

5. **Keep the original failure evidence**: retain the failure stage and a
   reviewed, redacted error, or say that no relevant entry is available. Do
   not enable debug logging, restart the agent or change its runtime merely
   to obtain a log entry. Use the existing observations before deciding that
   any configuration repair is needed.

### PVE Backups Not Showing (Recovery)

Pulse's **server collects PVE backup inventory through the saved Proxmox API
connection**, including storage and storage-content requests. A working host
agent or successful `--enable-proxmox` setup does not prove that this separate
API collection is current. Guest-agent disk readings are not backup inventory.

1. **Check existing evidence in Proxmox first.** In the native PVE interface,
   identify the existing archive's node, storage, guest type/ID and time. Do not
   run another backup or restore to create evidence. A missing Pulse row is not
   proof that the archive is absent, and an OK task does not prove guest thaw.
2. **Compare the same source in Pulse.** Open **Proxmox → Backups → By date**
   and check the selected connection and filters against that archive. Coverage
   posture is a different reading: expand its explanation rather than treating
   an unprotected badge as a missing backup. Direct PBS collection and backups
   seen through PVE are distinct sources; see [PBS data sources](PBS.md#data-source-indicator)
   and [Recovery](RECOVERY.md#missing-or-inconsistent-evidence).
3. **Inspect ordinary collection, not a new probe.** In **Settings →
   Infrastructure**, check the affected saved PVE connection and existing
   status. Keep connection/agent liveness separate from backup collection
   freshness; use existing collection timestamps where available, and retain
   the original redacted error and time. The server checks online nodes and queryable storage configured for
   backup content. A failed, unavailable or partial read is not an empty
   inventory; a successful connection test is not proof of sustained collection.
4. **Repair access only when the evidence supports it.** Ask the Proxmox
   administrator to compare the actual rejected endpoint and installed PVE
   version with the configured service user and token's effective storage
   permissions. With privilege separation, both user and token ACLs must allow
   the request, including the relevant scope and inheritance. Audit-only
   inventory access does not establish access to every backup-content request.
   Do not apply blanket storage-administrator ACLs merely because a table is
   empty, disable privilege separation or use an administrator token as a test.
   See [Proxmox permission checks](TROUBLESHOOTING.md#check-permissions-proxmox).

**Do not delete the monitored node, remove registration state or rerun setup as
a diagnostic.** Setup can rotate an existing API token and change permissions;
it is not a harmless refresh. Preserve the connection, credentials, registration
state and backup/history data. Make any evidenced configuration repair through
normal maintenance outside backups, then observe ordinary polling without
manual guest-agent probes, restarts or repeated **Test Connection** requests.

For freeze-enabled backups, follow the [backup safety precaution](VM_DISK_MONITORING.md#backup-safety).
It is not an incident recovery procedure or proof of a repaired thaw failure.
If reporting a continuing mismatch, retain the running server version, source,
original time, relevant missing privilege or redacted error and the differing
native/Pulse observations. Keep token secrets, full ACL listings and private
infrastructure details out of public reports; follow [Getting Help](TROUBLESHOOTING.md#-getting-help).

### Agent URL and executable checks

**Pulse URL reachable** and **Agent binary available** are preflight results.
That check does not download or run the agent. **Binary checksum verified**
comes later. It checks the download, not whether the binary can start or
accept the Pulse URL.

Use [HTTPS on Pulse](CONFIGURATION.md#-https--tls) or an HTTPS reverse proxy
for a new install. Choose an address the monitored host can reach and a
certificate it trusts. If the UI copies a different address, set
`PULSE_AGENT_CONNECT_URL` on the Pulse server and copy a fresh command. This
changes new commands, not the addresses saved by existing agents.

The Unix installer only accepts plain HTTP for local or private server
addresses. `--insecure` skips TLS certificate verification. It does not
change the HTTP address check.

- **`Could not run the downloaded agent`:** the installer could not start
  the file for this check. See the mount check below. Make sure the download
  matches the host's OS and CPU. Leave mount restrictions in place.
- **`Could not validate the Pulse URL`:** the installer could not confirm
  that the agent accepts the address. Older installers also use this message
  when the downloaded agent cannot start. The message alone does not tell you
  whether HTTP caused the failure.
- **`The downloaded agent rejected the Pulse URL`:** the agent did run and
  rejected the address. For HTTP, check that the address is local or private
  from that host. If it is a hostname, check where it resolves. For HTTPS,
  check the hostname and port, with no credentials, query string or fragment
  in the URL. This is an address check, not a certificate or sign-in test.
- **`The downloaded agent did not complete its Pulse URL check`:** no address
  verdict. Keep the original error and check that the installer and download
  match the Pulse server version shown in the output, before changing the
  address or its trust settings.

The first check normally runs from the temporary download directory. On
installations that run the agent directly from the installation directory,
the installer can check it again there before replacing the service. The
error alone does not tell you which path was checked or why it failed.

On Linux, `findmnt --uniq -n -o VFS-OPTIONS --target /tmp` reads the default
temporary download mount without starting another install. Use the actual
download directory if the installer used a different `TMPDIR`. For QNAP's
staging default, see
[Installer fails with not enough free disk space](#installer-fails-with-not-enough-free-disk-space).
For the later check, use the installation directory as the target. If both
checks apply and you cannot tell which one failed, inspect both mounts.
`noexec` means files cannot run from that mount. Its absence does not prove
that the binary can start. On TrueNAS SCALE where both `/tmp` and `/data` are
`noexec`, Pulse v6.12.0 and later run the URL check from `/root/bin` and keep
the stored copy in `/data/pulse-agent` in sync across self-updates. See
[Agent install stops at the URL check on SCALE](TRUENAS.md#agent-install-stops-at-the-url-check-on-scale)
for mount checks and the API-only option.

### Proxmox or PBS auto-registration times out or queues

Proxmox VE and PBS agents periodically call `POST /api/auto-register` to check
or complete registration. On `v6.10.0` and `v6.11.0-rc.2`, Pulse
resolves configured Proxmox hostnames and incoming candidate hostnames while
holding the registration lock. If monitored nodes use short hostnames that fail
DNS lookup slowly on the Pulse server, repeated agent retries can pile up in the
registration queue and increase server memory while normal polling keeps
working.

- **Fix:** update the Pulse server to `v6.11.0` or later. If you cannot update
  yet, make those short hostnames
  resolve on the Pulse server (for example through local DNS or `/etc/hosts` on
  the Pulse host or container), or configure resolvable FQDNs or IP addresses
  for the Proxmox connections. Normal retries drain the backlog once DNS
  lookups stop timing out. Do not rotate API tokens, delete saved connections,
  or reinstall agents just to clear a DNS-blocked registration queue.
- **Starting in `v6.11.0` (including `v6.11.0-rc.3`, not in `v6.10.0` or `v6.11.0-rc.2`):** Pulse
  resolves configured Proxmox hostnames and incoming candidates before taking
  the registration serialization gate, bounds each lookup to 2 seconds across up
  to 8 concurrent workers per request, reuses both positive and negative results
  within that request, and drops cancelled or timed-out callers from the wait
  immediately instead of queuing behind an unresolvable hostname. Starting in
  `v6.12.0`, a request runs up to 32 lookups at once, and one agent whose
  address does not answer no longer holds up the others. Registration notices in the
  web UI also use the Pulse server's clock, so a wrong clock on your computer
  does not hide them. See
  [Auto-Register (Public)](API.md#auto-register-public) for the endpoint
  contract.
