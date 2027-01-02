# Agent Security

Pulse agents incorporate several security mechanisms to ensure that the code running on your infrastructure is authentic and untampered with.

**Start with the least privilege that answers your monitoring question.** For
Proxmox VE, PBS, and PMG, that is usually no agent at all: API-only monitoring
with a read-only token covers inventory, status, and metrics, and the
generated setup script creates a privilege-separated monitoring token for it
(see [Proxmox Deployment Choices](#proxmox-deployment-choices)). Install a
host agent only where you want data the platform API cannot provide, and on
Linux consider the supported
[least-privilege profile](#least-privilege-agent-profile) before the root
default.

## Agent Privilege Model

Pulse's Linux/systemd installer runs the unified agent as `root` by default.
That is intentional for full host telemetry: disk SMART data, mdadm/RAID state,
temperature sensors, Docker or Podman socket reads, Proxmox host-local details
that are not available through the API, and some NAS/platform integrations
commonly require root or equivalent local privileges. On Linux/systemd hosts,
the supported alternative is the least-privilege profile documented below; it
trades the root-only collectors it has not been granted for a dedicated
non-root service user.

Treat a host agent like other infrastructure monitoring software with local
root read access:

- install it only on hosts you trust Pulse to monitor;
- keep the agent token scoped to that Pulse server;
- keep the local command-authority profile `monitoring-only` unless you
  explicitly accept the transitional combined command runtime;
- update from signed release assets rather than arbitrary branch snapshots.

The agent is primarily an outbound reporter to your Pulse server. By default it
binds the health and Prometheus endpoints to `127.0.0.1:9191`, so a root agent
does not expose that HTTP surface to the network unless you explicitly opt in.
Set `--health-addr :9191` only when you intentionally scrape the agent from
another host. Use `--health-addr ""` or `PULSE_HEALTH_ADDR=off` to disable the
listener.

Generated Linux/systemd units also include conservative sandboxing such as
`NoNewPrivileges=true`, `PrivateTmp=true`, kernel/control-group write
protection, a private umask, and setuid/personality restrictions. Those
directives reduce service blast radius while keeping the filesystem and device
access needed for full host telemetry, Proxmox token setup, SMART, Docker, and
NAS integrations.

Disk monitoring normally filters pseudo-filesystems such as `tmpfs`. The local
`--disk-include` option can opt a specific device or mount point back into
capacity monitoring, for example a log2ram `/var/log` mount. This reports
filesystem capacity and usage metadata. It does not read or transmit file
contents. Local `--disk-exclude` rules still take precedence.

On a Linux Proxmox VE cluster host with `--enable-proxmox`, the root agent also
discovers online sibling cluster nodes through `pvesh get /cluster/status` and
runs `sensors -j` on those peers using Proxmox's inter-node root SSH keys
(each of `/root/.ssh/id_ed25519` and `/root/.ssh/id_rsa` that exists, with
`StrictHostKeyChecking=no` and `UserKnownHostsFile=/dev/null`, bounded to 8
seconds per peer and 15 seconds total). Peer failure warnings name the peer,
key paths, and failure reason but never log the peer's output. Set `--disable-cluster-peer-sensors` or
`PULSE_DISABLE_CLUSTER_PEER_SENSORS=true` locally on the agent to disable peer
discovery and inter-node SSH while keeping local host, SMART, Ceph, and Proxmox
reporting active. Centralized agent profiles cannot override that local opt-out,
and the Pulse server only applies sibling readings from a linked reporter in the
same Proxmox connection (or a fingerprint-proven view of the same node) inside
that reporter's lease. See
[Proxmox cluster peer sensor collection](TEMPERATURE_MONITORING.md#proxmox-cluster-peer-sensor-collection).

Passive host network and accelerator telemetry stays bounded to endpoint and
device metadata. On Linux, routing and resolver reads inspect `/proc/net/route`,
`/etc/resolv.conf` (and `/run/systemd/resolve/resolv.conf` when only loopback
stubs are listed) for up to `8` default gateways and `8` DNS servers. Passive
peer reads inspect `/proc/net/tcp` and `/proc/net/tcp6` for at most `128`
unique established internal peer pairs per snapshot, keeping only private RFC
1918, IPv6 ULA (`fc00::/7`), and RFC 6598 CGNAT or overlay (`100.64.0.0/10`)
addresses while discarding public internet, loopback, link-local, multicast,
and self-IP sockets on the host before transmission. No packet capture, socket
payload, or process command line is collected. Docker accelerator reporting
inspects only container runtime and device mappings (`/dev/nvidia*`,
`/dev/kfd*`, `/dev/dri*`, `/dev/apex*`, `/dev/hailo*`) to emit bounded class
labels (`GPU`, `AMD GPU`, `iGPU`, `TPU`, `NPU`, at most `8` labels of up to
`24` characters each).

For a container the runtime marks unhealthy, the Docker module reads the last
health-check result on the host and reports why it failed as one of a fixed
set of reason codes (for example connection refused or an HTTP status), with
the exit code and the number of failures in a row. The health check's output
and its command are never sent.

Container log text is content and stays on the host by default. The local
`--enable-failure-logs` option (or `PULSE_ENABLE_FAILURE_LOGS=true`) is a
separate boundary, like custom sensors: it does not enable remote commands,
`--enable-commands` is not required, and the server cannot turn it on or
choose what is read. With it on, the Docker module reads the last lines of a
container only after that container has failed, at most 30 lines and 4 KB,
once per failure, masks credential-shaped values on the host and sends the
result with its report. The server masks and bounds the lines again when it
receives them. Masking is pattern-based and is not a guarantee: a secret in an
unrecognised shape is sent as written. The lines are stored with the
container's current state, are readable by anyone who can read that container
in Pulse, and reach the configured AI provider when Patrol reads the container
(or legacy Pulse Mobile chat until 31 March 2027), where they also stay in that
run's saved record. Pulse
does not put them in an alert message. Patrol can quote from them in a
finding, and a finding can be sent as a notification.

A second local option, `--enable-live-logs` (or `PULSE_ENABLE_LIVE_LOGS=true`),
also lets log text leave the host. It is off by default and the server cannot
turn it on. With it on, an organization administrator, or an API token with
`docker:manage`, can request the latest lines of any container on that host,
healthy or not. The same 30-line and 4 KB limits and masking apply, and the
server does not store the result. See
[Follow a Compose container's logs](DOCKER.md#follow-a-compose-containers-logs).

Fresh installs use a local `monitoring-only` command-authority ceiling and a
credential without `agent:exec`. Remote configuration cannot promote that
service. That ceiling also governs the Docker agent module in both foreground
and Windows service runtimes, rejecting legacy `update_container` and
`update_all` commands in server report responses regardless of server settings.
On Windows services, the local `CommandAuthorityProfile`,
`DisableUpdateChecks`, and `DisableRegistryCredentials` settings are forwarded
to match foreground behavior. By default (when `DisableRegistryCredentials` /
`--disable-registry-credentials` / `PULSE_DISABLE_REGISTRY_CREDENTIALS` is off),
the Docker agent module resolves host Docker/Podman registry credentials locally
both for image update checks and to pass Docker's `X-Registry-Auth` header to
the local daemon during governed container `ImagePull` updates (introduced in
v6.11.0-beta.3). Those host credentials stay on the agent host and are never
sent to the Pulse server, and enabling `DisableRegistryCredentials` disables
host credential reads for both update checks and pulls. Image-update registry
lookups share a bounded 2-minute per-cycle budget (at most 60 seconds per
lookup), and an incomplete cycle fails rather than sending a partial container
list so a slow or unreachable registry does not drop containers from the host. When signed remote configuration is required
(`PULSE_AGENT_CONFIG_SIGNATURE_REQUIRED=true`), an unsigned `commandsEnabled`
flag in a host report acknowledgement can still turn command execution off, but
cannot enable it. Enabling commands then waits for a verified response from the
signed remote configuration endpoint. Selecting **Allow Pulse to run commands on this host** at install time (the combined
command profile) adds `--enable-commands`, records `command-capable`, and issues an execution-
scoped credential. The root monitoring process can then also accept server
command requests through the existing policy and approval surfaces. Existing unmarked services upgrade as `legacy` during the migration window so upgrades do not silently revoke an operator's prior command choice. Agent Doctor shows the process privilege, local authority ceiling, and credential execution scope separately and warns about mismatches. Both Agent Doctor and the Connections table anchor agent and connection activity ages to live server wall time rather than the browser's local clock, so a skewed workstation clock does not misreport active agents as stale.

On a monitoring-only host, a non-read-only administrator or organization manager session with `settings:write` access that clicks a locked container **Update** pill (in Docker Overview, the container detail drawer, or Workloads) or a disabled container **Start**, **Stop**, or **Restart** control, or a non-read-only session clicking **Enable remote commands** inside **Settings → Infrastructure → Manage**, opens the **Enable remote commands** dialog directly. That dialog keeps the host-side trust boundary intact: it mints a host-scoped command-capable token only when an authorized session with `settings:write` access clicks **Generate command** (matching `POST /api/agent-install-command`), caches that in-flight token in tab memory for the host until commands reconnect so accidental closes do not mint duplicate tokens, keeps the shell script collapsed behind **View command** beside **Copy command**, offers a collapsible **Self-signed HTTPS certificate?** disclosure (with a custom CA certificate path or explicit `--insecure` opt-in) when Pulse uses HTTPS, and still requires running the update command on the host itself. Running that command as root is the local consent that changes an agent saved as `monitoring-only` to `command-capable`. For a least-privilege (`typed-helper-summary`) host, the dialog does not mint a root command token and instead points to **Open Agent Doctor** (when the session can read infrastructure settings) to issue and install a separate action-runner credential. Sessions without organization-settings write access (such as non-admin viewers or scoped API tokens without `settings:write`) keep locked **Update** pills and disabled container lifecycle controls passive with no token-generation triggers, and hide **Generate command** if the dialog is opened from **Settings → Infrastructure → Manage**. In read-only sessions, container **Update** pills stay read-only status badges, container **Start**, **Stop**, and **Restart** controls are replaced by `—` in table rows and omitted from the resource detail drawer, and **Settings → Infrastructure → Manage** hides **Enable remote commands**.

When remote commands are already enabled on the host but its command channel is offline (`command_agent_disconnected`), the locked amber **Update** pill does not open the **Enable remote commands** dialog or mint a new token. Instead, it links directly to [Command agent is not connected](DOCKER.md#command-agent-is-not-connected) with tooltip and accessible label `Update available. Command channel to <host> is offline. Open Help for the connection checks.` so you can inspect the command connection rather than reinstalling the agent or retrying blindly. Other update refusals, including when host command access is unknown, stay on the passive locked **Update** badge displaying the refusal reason.

Custom numeric sensors are a separate, local configuration boundary. Enabling
them with `--custom-sensors-file` does not enable remote commands and
`--enable-commands` is not required. The server cannot add or alter a custom
sensor command. The agent accepts only absolute executable paths with no
arguments or shell interpretation, bounds concurrency, time, and output, and
revalidates the command before every run. On POSIX systems the configuration,
commands, and immediate command directories must pass ownership, symlink, and
write-permission checks. Treat the configured executables as trusted agent
code: the service commonly runs as root, so only administrators should be able
to replace them.

Agent command tokens must be bound to a host or agent identity before command
registration is accepted. Pulse-minted install-command tokens for the generic
host and Proxmox flows are the only first-use exception: because the server
mints them before the installer knows the final hostname, Pulse binds them to
the first command agent that registers with that token. Those tokens also carry
the operator's command-policy choice into the first accepted report so a stale
policy from an earlier installation cannot immediately disable the replacement
agent. Generic unbound `agent:exec` tokens still fail closed. First-use
install-token bindings, legacy migrations, and ID backfills are refused when
another unexpired token in the same organization already holds the live command
session, the live host record, or a durable token binding for that agent ID,
leaving the refused token unbound. Exclusive ownership is also enforced on
already-bound command registrations: if you reinstall a commands-enabled agent
with a fresh install token while an older unexpired token in the same
organization remains bound to that host's agent ID, subsequent command-channel
registrations fail closed. Generating another install command only mints another
token and repeats the refusal. The server refusal warning logs the conflicting
token IDs and names (`bound_by_token_ids` and `bound_by_token_names`) so you can
identify the exact superseded token. Instead, open **Settings → Security → API
Access**, revoke the older superseded token bound to that host, and let the
running agent reconnect its command channel. Command sessions are scoped to a single
organization (default or the token's single bound organization), reject control
characters in agent IDs, and enforce a **10-second** write deadline on
WebSocket text writes so a stalled agent connection is closed instead of
pinning action dispatch.

On command-capable hosts, default read-only auto-approval also confines log and
inspection arguments:

- Host log reads (`cat`, `head`, `tail`, and `grep`) under `/var/log` are
  opened directly by the host agent beneath `/var/log` (symlink-safe, up to
  `256` files per command) and passed to the program through `/dev/fd`
  descriptors rather than raw path names. Because guest commands run inside
  `pct exec` or `qm guest exec` where host `/var/log` confinement does not
  apply, container and VM log reads require explicit approval rather than
  auto-approval.
- Auto-approved `pvesh get` commands are limited to listed non-credential API
  subtrees (`version`, `nodes`, `storage`, `pools`, and selected `cluster/*`
  read paths) and refuse `file-read`, `file-restore`, `extractconfig`,
  `cloudinit`, `report`, `subscription`, `scan`, and `query-url-metadata`
  segments.
- Auto-approved `docker` and `podman` `--format` templates allow only direct
  field selections (such as `{{.State.Status}}` or `{{json .Mounts}}`) and
  refuse functions, loops, pipelines, or credential-named fields that could
  strip output masking. Other read-only inspection commands similarly require
  approval when passed state-changing or arbitrary-file-reading options (such
  as `lsblk --sysroot`, `ss -K`, `-D`, or `-F`, or `journalctl --vacuum-*`,
  `--file`, or `--root`).

### Read-Only Outbound Proxmox and PBS API Proxy

Monitoring-only `--enable-proxmox` agents on Proxmox VE or Proxmox Backup Server
hosts behind NAT or firewalls can serve strictly read-only `GET /api2/json/...`
Proxmox API polls over an outbound WebSocket without enabling `--enable-commands`,
granting `agent:exec`, opening inbound firewall ports, or running a VPN:

- **Dedicated read-only channel:** The monitoring-only proxy client connects to
  `/api/agent/proxmox-proxy/ws`, opens no `operation-receipts.db`, and rejects
  every server frame except `pong` and `proxmox_api_proxy`. On the server,
  admitted proxy sessions are stored in a separate `proxmoxProxyAgents` table
  that is never visible to `ExecuteCommand`, `ReadFile`, host updates, Docker
  actions, or guest lifecycle operations. `/api/agent/ws` continues to reject
  `monitoring_collector` tokens unchanged.
- **Token and identity binding:** `/api/agent/proxmox-proxy/ws` requires a
  non-expired API token with `agent:report` scope bound to at most one
  organization (multi-organization tokens are rejected) and enforces existing
  `bound_agent_id`, `bound_hostname`, and token-identity ownership checks.
- **Read-only schema and response bounds:** Proxy requests allow only closed
  targets (`pve` or `pbs`) and `/api2/json/` paths with no HTTP method or body
  fields, reject path traversal (`..`), query/fragment/backslash delimiters, and
  control characters, and enforce a **30-second** default (**60-second** max)
  timeout, an **8 MiB** uncompressed response cap, and a **768 KiB**
  base64-gzipped frame cap.
- **Local credentials and loopback TLS pinning:** The agent keeps its local
  read-only Proxmox API token on disk with mode `0600`
  (`proxmox-pve-proxy.json` or `proxmox-pbs-proxy.json` in the agent state
  directory) rather than sending Proxmox credentials to Pulse, dials only local
  loopback (`https://127.0.0.1:8006` for PVE, `https://127.0.0.1:8007` for PBS),
  and pins the local daemon's leaf certificate when readable
  (`/etc/pve/local/pve-ssl.pem` for PVE, `/etc/proxmox-backup/proxy.pem` for PBS).
  A custom or ACME certificate in `/etc/pve/local/pveproxy-ssl.pem` is used instead
  when the PVE node has one.
- **Direct API-only remains preferred when reachable:** Use direct API-only
  connections when Pulse can reach PVE or PBS over your LAN or VPN. Split-port
  agent ingest carries `/api/agent/proxmox-proxy/ws` as well, so this also works
  when the host can reach only the agent port.

#### Choose the polling route in Settings

From `v6.12.0`, you can set the route without using the API:

1. Install the agent with `--enable-proxmox` on the Proxmox VE or PBS host itself.
   The agent only reads the Proxmox API on its own machine.
2. Open **Settings → Infrastructure** and edit the saved PVE or PBS connection.
   The choice isn't offered while you are adding a new one.
3. Under **API polling route**, choose **Via agent:** followed by the agent's
   name. Agents already matched to this connection are listed first and marked
   **paired**.
4. Select **Test connection**, then save.

The **Agent proxy** badge shows that you saved **Via agent**. An agent
heartbeat tells you the agent is reporting. **Test connection** checks the
agent channel separately. None of these confirms how background polls reach
the API.

**Keep direct access blocked at the firewall if your site requires it.**
In `v6.12.0-beta.1`, Pulse can still poll directly on startup if the connection
has a saved API token. With direct access blocked, check that guest and
backup readings keep updating after you save and when the agent reconnects.

To go back, choose **Direct polling (from Pulse server)**.

If the agent sends to this Pulse server as an
[observer destination](UNIFIED_AGENT.md#observer-destinations), update the agent
to `v6.12.0` too. The route also needs that destination's `provisionProxmox`
setting to be on, which is the default. If you turned it off, read
[what it allows](UNIFIED_AGENT.md#choose-telemetry-only-or-proxmox-registration)
before changing it. Older agents open the proxy channel only to their primary server.

## Proxmox Deployment Choices

You do not need a Pulse agent on every Proxmox-related host just to see basic
cluster inventory and utilization. Start with the least-privilege path that
answers your monitoring question:

**API-only does not mean guest-agent-free.** VM guest filesystem and memory
collection can still send active requests on the channel used by freeze-enabled
backups. Read permissions and the absence of a host agent do not prove backup
safety. For an affected installation, follow the
[backup safety precaution](VM_DISK_MONITORING.md#backup-safety), including the
monitoring/alert outage while Pulse is stopped; do not add permissions or send
manual probes during a freeze or thaw.

| Goal | Recommended path | Host privilege needed? |
|---|---|---|
| PVE/PBS/PMG inventory, node status, VM/container status, storage usage, and normal Proxmox API metrics | Add the Proxmox connection with a read-only or narrowly scoped API token | No |
| PVE or PBS behind NAT/firewalls without opening inbound API ports or a VPN | Install the monitoring-only agent with `--enable-proxmox` and [choose it as the polling route](#choose-the-polling-route-in-settings) so read-only `GET /api2/json/...` runs over `/api/agent/proxmox-proxy/ws` without `--enable-commands` or `agent:exec` (see [Read-Only Outbound Proxmox and PBS API Proxy](#read-only-outbound-proxmox-and-pbs-api-proxy)) | Yes (host agent on the PVE/PBS node, while direct API-only stays preferred when reachable directly) |
| VM filesystem usage and guest information through QEMU Guest Agent | On PVE 9+, use `VM.GuestAgent.Audit` for intended guests. PVE 8 uses the legacy `VM.Monitor` privilege, which is broader and [also allows running commands in those VMs](VM_DISK_MONITORING.md#%EF%B8%8F-permissions) | No host agent for the Proxmox node |
| Linux guest-memory detail by reading `/proc/meminfo` through QEMU Guest Agent | On PVE 9+, this separate read also needs `VM.GuestAgent.FileRead`; PVE 8 uses `VM.Monitor`. Leave file reads denied if they are not intended — Pulse setup does not grant file-read access automatically | No host agent for the Proxmox node |
| Configured LXC filesystem capacities and usage | Install the Unified Agent on the owning PVE node; the safe profile uses [socket-free discovery and bounded mount probes](#proxmox-lxc-filesystem-readings-with-the-typed-helper) | Yes, but the safe profile confines it to the root helper rather than a root collector |
| Docker/Podman containers inside a VM or LXC through guest-local reporting | Install the agent inside that VM/LXC with Docker/Podman monitoring enabled, or use another explicit guest access/reporting path | Requires runtime-socket access: root-equivalent for a rootful daemon, or a collector-owned rootless socket |
| Docker containers inside an LXC from a Proxmox host agent | Turn on **Discover Docker in LXC guests** in Settings → System → General (admin only), or start Pulse with `PULSE_ENABLE_PROXMOX_GUEST_DOCKER_INVENTORY=true` to lock it on; optionally limit guests with `PULSE_PROXMOX_GUEST_DOCKER_INVENTORY_VMIDS=101,102` | Requires a root/equivalent Pulse agent on the Proxmox node and explicit server opt-in |
| Host SMART, temperatures, local ZFS/Ceph/mdadm detail, arbitrary mount reads, and full host telemetry | Install the agent on that host | Varies: the safe typed helper covers SMART; capabilities outside the matrix still require the explicit root/full-telemetry profile |
| Kubernetes node/pod monitoring from a cluster | Use the Kubernetes agent/DaemonSet profile | Depends on whether host metrics are enabled |

**Filesystem auditing does not require Linux memory-file access on PVE 9+.**
Windows has no `/proc/meminfo`; a failed read of that path is not evidence
that Windows disk collection needs `VM.GuestAgent.FileRead`. A permitted read
does not by itself prove fresh readings, workload health or backup safety.
Review the [guest-read permission boundaries](TROUBLESHOOTING.md#check-permissions-proxmox)
for the intended target, keeping privilege separation enabled. Repeated optional
403s are not a reason to widen access, install another agent or rerun setup;
use the [optional-read explanation](TROUBLESHOOTING.md#optional-proxmox-checks-return-403-repeatedly)
and existing observations instead of manual guest-agent probes.

**Why Pulse setup omits `VM.GuestAgent.FileRead` on PVE 9+:** Proxmox cannot
restrict `VM.GuestAgent.FileRead` to `/proc/meminfo`. Granting it on `/` lets
anyone holding the Pulse API token read any file accessible to `qemu-guest-agent`
(typically running as `root` or `SYSTEM`) inside every QGA-enabled VM — including
`/etc/shadow`, SSH keys, and application or database secrets. For cache-aware
Linux VM memory without arbitrary guest file reads, prefer QEMU memory ballooning
or a guest-local Pulse agent. Only add `VM.GuestAgent.FileRead` manually (and
scoped as narrowly as possible) if you explicitly accept that blast radius. If
an earlier Pulse setup (v5.1.23–v6.8.0) added `VM.GuestAgent.FileRead` to your
`PulseMonitor` role on PVE 9+, inspect `pveum role list` and remove it without
rotating the token (for example, `pveum role modify PulseMonitor -privs "Sys.Audit,VM.GuestAgent.Audit,Datastore.Audit"`, or run Setup Doctor from this release).

Inside-guest runtime visibility is explicit. Installing the agent inside a VM or
LXC authorizes that guest-local agent to report Docker/Podman monitoring data
according to its local module flags. A Proxmox node agent does not look inside
LXCs by default. Its automatic LXC filesystem collector is a node-local
capacity query only. On cgroup v2 PVE hosts it finds running guests from the
node's container configs and cgroup state, reads each running guest's init
process ID and status from cgroup and `/proc`, and measures mount capacity with
statfs through `/proc/<pid>/root`. Root or explicitly `--grant-pct` collectors can fall back to
`pct list` and `pct df <vmid>` (with `lxc-info` where permitted) when discovery or a mount probe fails.
That command path is not usable inside the isolated typed helper; see
[helper-backed LXC readings](#proxmox-lxc-filesystem-readings-with-the-typed-helper). It reports
mount keys, volume labels, mount paths, and capacity/usage numbers. It does not
run a command inside the guest or read guest file contents, environment, or
container-runtime metadata. Only [package update checks](#package-updates-on-a-command-enabled-collector),
which are off by default, do that. It skips guests reported stopped and bounds command
time, output, guest count, and disk count.

The node agent can collect Docker container inventory from LXC guests
through `pct exec`, but only after an explicit server-side opt-in: the
admin-only **Discover Docker in LXC guests** toggle in Settings → System →
General, or starting the server with
`PULSE_ENABLE_PROXMOX_GUEST_DOCKER_INVENTORY=true` (which locks the toggle).
These commands go only to the agent linked to the guest's own node on its
connection, never to another machine that shares the node's name.
Inventory collection is disabled by default, can be VMID-allowlisted, and is
limited to the Docker page summary path: Docker host/runtime version, container
ID, name, image, state/status, ports, and aggregate `docker stats` counters.
It does not run `docker inspect` and does not collect guest environment values,
mount sources, container commands, files, or process details. The lighter
socket-presence hint remains separately available through
`PULSE_ENABLE_PROXMOX_GUEST_DOCKER_DETECTION=true`.

For VMs, a Proxmox host agent still cannot see Docker/Podman inventory without
guest cooperation such as a guest-local Pulse agent, QEMU guest-agent mediated
integration, SSH, or an explicitly exposed Docker/Podman reporting endpoint.

If Proxmox API data is enough for your use case, prefer API-only monitoring and
do not install a host agent just because the installer exists. Install agents
where you need data that Proxmox cannot provide through its API, or where the
data lives inside a guest/container rather than at the Proxmox node layer.
The Settings Proxmox setup flow uses this API inventory path as the default;
the host telemetry agent path is for the full-telemetry cases above.
Generated API Inventory setup still needs a one-time privileged shell on the
Proxmox host so it can create the `pulse-monitor` account, token, and ACLs, but
steady-state monitoring uses the Proxmox API rather than a root Pulse agent.
For PVE, the generated script creates a privilege-separated API token and
mirrors the generated read/monitoring ACLs onto both the service user and the
token. For PBS, the generated script grants the `Audit` ACL to both the service
user and token. When generating a Proxmox setup command, the browser validates
the setup token's expiry against live server wall time rather than the local
workstation clock so a fast or DST-skewed browser clock does not reject a valid
setup token.

## Least-Privilege Agent Profile

For a standard Linux systemd host, the stronger opt-in profile is:

```bash
install.sh --least-privilege --enable-privileged-helper ...
```

This profile keeps the networked collector unprivileged and keeps both the
collector and helper binaries root-owned. Its installer token lives under the
root-owned `/etc/pulse-agent` directory with `root:pulse-agent` group-read
access; mutable identity, buffering, and enrolled monitoring-token state remain
under the collector-owned state directory. The collector is not added to the
rootful Docker group and cannot enable command execution. Automatic binary
replacement uses a separate typed transaction: the collector downloads and
self-tests a signed artifact inside its fixed quarantine, while the helper
revalidates ownership, digest, ELF shape, and signature before promoting it to
root-only staging and atomically activating it. A failed process restart asks
the helper to restore the identity-bound last-known-good binary; there is no
collector-writable direct-replacement fallback.

Exceptional telemetry crosses `/run/pulse-agent/helper.sock` to a separate
root process. The socket admits only the `pulse-agent` UID, and the helper has
no Pulse URL or API token and runs in a private network namespace rather than
the host network namespace. Its protocol exposes bounded,
versioned SMART, Proxmox LXC filesystem, and fixed-endpoint container summary
snapshots, not a shell, executable path, device path, VMID, daemon endpoint,
environment, or caller-selected arguments. The helper
service keeps `PrivateNetwork=true`, `RestrictAddressFamilies=AF_UNIX`,
`NoNewPrivileges=true`, `ProtectSystem=strict`, and `ProtectHome=true`.
The private network remains required on every architecture. In particular,
systemd does not enforce `RestrictAddressFamilies` on native 32-bit x86;
`SystemCallArchitectures=native` does not change that. The address-family
property is not, by itself, proof that IP socket creation is denied. Do not
remove `PrivateNetwork` to work around a telemetry failure.
It also bounds the helper cgroup to `TasksMax=64`, `LimitNOFILE=256`, and
`MemoryMax=256M`. These limits leave headroom for the typed helper and its
short-lived platform tools while preventing an overridden or malformed request
from consuming unbounded process, descriptor, or memory resources.
`PrivateDevices` is intentionally not enabled because SMART needs the host
block devices. If the helper is missing, incompatible, or rejects a request,
only the affected telemetry disappears; the collector does not fall back to
sudo, root, or a broader local command path.

The installer treats the effective systemd configuration as part of the safe
profile boundary. The collector, helper service, helper socket, and an
installed action runner must load from the installer-owned `FragmentPath` with
no `DropInPaths`. Their effective executable, identity, environment-file,
address-family, network, and filesystem-hardening properties must match the
rendered profile. A healthy socket or process cannot override that check.

The typed-helper profile cannot be combined with `--grant-smart` or
`--grant-pct`. The collector never joins the rootful Docker group. When no
collector-owned rootless socket is available, the helper preserves only
container ID/name/image/state/status/creation summaries; reports identify this
as `collectionMode: typed-helper-summary`. Stats, images, volumes, networks,
storage, Swarm, registry update checks, and lifecycle actions remain unavailable.
A separately scoped rootless runtime socket is required for full collection.
The profile is
currently explicit rather than the installer default. You can inspect, apply
and roll it back on Linux systemd hosts. See
[what has been tested](#safe-profile-support-and-qualification-matrix) before
you choose it.

Least-privilege installs keep mutable telemetry state under the collector
account, but keep installer lifecycle authority separate under
`/etc/pulse-agent`: the saved connection record is root-owned and private, and
the offline installer is root-owned, non-writable by the collector, and checked
against its adjacent root-owned SHA-256 record before it can recover uninstall
state. Collector-owned `agent-id` input is read through a bounded no-follow
descriptor path. Uninstall only recursively removes a state directory when an
explicit, platform-selected, or protected lifecycle record authorizes that
exact path; otherwise it leaves the directory for manual repair.
For a streamed install, the offline copy is downloaded only by the root-trusted
lifecycle client using the configured CA or exact certificate fingerprint,
with environment proxies and redirects disabled, and is persisted only after
its SSH signature passes the embedded release-key check. Credential-bearing
uninstall uses that same authenticated transport and keeps the local service,
credential, and recovery state when the server cannot durably confirm removal.

### Proxmox LXC filesystem readings with the typed helper

The current helper can collect LXC filesystem readings **without `pct` or
`lxc-info` requests**. It reads the owning node's container configuration,
finds running guests and their init processes through cgroup v2 and `/proc`,
and measures configured mounts with the bounded filesystem prober. It does not
execute a command inside a guest, read guest file contents or accept a
caller-selected VMID or path.

Proxmox's `pct` and `lxc-info` commands use host-network-namespace Unix IPC.
Their fallback cannot recover a failed discovery or mount probe inside
`PrivateNetwork=true`. On a cgroup v1 host, or when a running guest's state
cannot be established, the helper can therefore report degraded or unavailable
inventory rather than a complete list. Independent SMART and API readings can
still work; a successful SMART reading does not establish LXC helper health.

Use the existing reading's status, age and collection path before treating
missing filesystems as missing guests. Keep the Pulse server, collector and
helper versions separate; a newer guide or collector alone does not establish
that the installed helper has this path. Older helper versions relying on
`pct` can fail even when SMART works. Prefer the existing Proxmox API connection
for the readings it already provides, without claiming it covers every mount.
Do not remove `PrivateNetwork`, add a unit override, enable a root/sudo
fallback, reinstall or restart anything merely to diagnose a missing reading.
Keep credentials and full service/configuration records private.

When an inventory succeeds only partly, operation v2 preserves the collected
rows and explicitly names omitted container IDs. The helper module stays
degraded, and omitted containers cannot refresh old filesystem readings.
Operation v1 remains complete-only; a newer collector uses it only when an
older helper explicitly rejects v2. An unavailable inventory is not an empty
healthy snapshot or zero disk usage. An installer-managed helper upgrade
restarts the verified helper after checking the effective isolated unit and
socket identity; a collector-only automatic update cannot replace its helper.

### Safe-profile support and qualification matrix

**Tested** below means the behaviour was exercised on a real operating system.
**Implemented, unqualified** means the code and its automated tests exist, but it
has not been proven on representative real hardware or providers. **Unavailable**
means the installer refuses it. The safe profile never falls back to a root
collector, the Docker group, sudo or a general command path. The last column
lists what still has to be tested or built.

| Platform or capability | How the safe profile handles it | What has been tested | Residual owner and removal condition |
|---|---|---|---|
| Proxmox VE/PBS/PMG inventory, status, storage, and ordinary metrics | Use an API-only connection with a narrowly scoped token. No host agent is needed | Supported independently of this profile | Host-local SMART, LXC filesystem readings and actions are not part of an API connection |
| Standard Linux systemd host telemetry and collector update | The unprivileged `pulse-agent` reads `/proc`, filesystem, network, RAID and hwmon data. Signed updates go through the root-owned helper and commit only after the server accepts a report | Tested on Ubuntu 24.04 arm64: install, migration, rollback, helper limits, rejection of unit overrides, updates and recovery to the last good version | Other distributions and providers, and an external review |
| Linux SMART telemetry | The no-network helper reads SMART. The caller cannot choose a device or arguments. If the helper fails, only SMART is missing or degraded, and the collector does not retry as root | Implemented, unqualified on representative physical disks | SATA, SAS, USB bridge and NVMe disks, including standby, permission failure and timeouts |
| Proxmox node-local LXC filesystem telemetry | The no-network helper uses [socket-free discovery and bounded mount probes](#proxmox-lxc-filesystem-readings-with-the-typed-helper). Failed discovery or probes stay degraded or unavailable, and command fallback works only outside the helper, in a separately chosen root or `--grant-pct` profile | Tested on one PVE 9.2.18 node with privileged, unprivileged and stopped guests. Readings matched `pct df` | Other PVE versions, timeouts, output limits and helper loss. Does not yet justify Proxmox host-agent parity or a default change |
| Rootful Docker or Podman inventory | The helper reports container ID, name, image, state, status and creation time only, marked `typed-helper-summary`. Stats, images, volumes, networks, update checks and actions are unavailable | The summary fallback was tested with Docker and Podman when the direct socket was lost | A full install, migration, restart and recovery run on rootful Docker and Podman |
| Collector-owned rootless Docker or Podman | Full monitoring through exactly one readable and writable socket that belongs to the `pulse-agent` user and a daemon that reports rootless mode. Sockets that are remote, unreadable, or owned by root or another user are rejected, and so is an ambiguous choice | Tested on Ubuntu 24.04 arm64 with Docker and with Podman | Rootless image updates and actions |
| Separate runner package update and package-cache cleanup | The root-owned `pulse-agent-runner` uses its own host-bound credential, accepts only typed requests and keeps durable receipts | Package-cache cleanup, refusal of out-of-date requests, credential rotation and revocation were tested on systemd | Every other runner operation, and package updates on representative hosts |
| Separate runner Proxmox guest and container lifecycle/update actions | The root-owned runner with typed requests, never the monitoring collector | Implemented, unqualified on representative PVE and container-runtime targets | Success, refusal, cancellation and reconnect behaviour on real targets |
| Appliance, non-systemd, Windows, and macOS host-agent profiles | Unavailable. The installer stops instead of silently installing a root-equivalent profile. Use the platform's API where it is enough, or the standard agent | Not covered | Platform-specific support |

Monitoring never implies remediation. On the supported Linux systemd profile,
an operator may separately enroll the typed action runner:

```bash
install.sh --least-privilege --enable-privileged-helper \
  --enable-action-runner --action-token-file /root/pulse-runner.token ...
```

Create that token through the authenticated action-runner credential endpoint
for the exact monitored host; do not reuse the collector token. The installer
keeps the runner binary, service, credential, health record, and receipts
root-owned. Disabling or uninstalling the runner leaves monitoring active.
The safe runner accepts only versioned host update/storage-cleanup, Proxmox
guest lifecycle, and container lifecycle/update requests. Generic shell,
`exec`, unrestricted `read_file`, and deploy operations are rejected.

**Settings → Infrastructure → Agent Doctor** presents this boundary as
evidence, not an inferred security grade. The collector reports whether it is
root, its service user and local command-authority ceiling, and whether the
typed helper, SMART helper, and `pct` helper are configured. Pulse separately
joins the current tenant's token inventory and admitted command sessions to
show whether the collector credential is known and execution-scoped, whether
a host-bound runner credential is active, and whether a compatible
`action-runner` / `typed_actions.v1` session is actually connected. Missing
evidence remains unknown; collector health never proves remediation readiness.
Role-marked monitoring credentials are also checked against the complete
collector allowlist: `agent:report` and `agent:config:read` are mandatory, while
`docker:report` and `kubernetes:report` are the only optional provider scopes.
Any other scope is a critical credential-authority diagnostic.

Runner enrollment is one host at a time. The issuance request must resolve to
exactly one non-conflicted monitored agent ID and normalized hostname in the
current tenant. The returned secret is shown once and held only in the open
Agent Doctor page's memory; it is not written to browser storage, a URL, a
diagnostic report, or an installer command. The generated handoff first prompts
for the secret through `/dev/tty` into the root-owned
`/etc/pulse-agent-runner/token` file with mode `0600`, then passes only that
file path through `--action-token-file`. Issuing again rotates the credential
for that tenant/host binding: Pulse durably replaces the previous record as one
transaction and restores it if persistence fails. A successful rotation makes
the previous secret invalid, so complete the new token-file handoff before
expecting a disconnected runner to reconnect.

The existing combined collector command path remains available only as the
explicit legacy/full-trust migration profile. It is not part of the typed
helper/runner security claim and will remain until supported command-enabled
installs have a runner enrollment path and live action-session parity has been
qualified.

That profile carries two typed actions: starting a stopped Proxmox VM or
container and, from `v6.12.0`, installing the machine's own APT package updates.
Nothing is
enabled by this. A machine opts in the way it always has, by installing the
collector with command execution, and package updates also need its local
permission for APT checks. The points below are about starting a guest.
[Package updates](#package-updates-on-a-command-enabled-collector) follow them.

- **Who can.** A collector that has command execution enabled, runs as root as
  the `pulse-agent` systemd service on a Proxmox node, keeps durable receipts
  and has passed a containment probe reports that it can start guests. Pulse
  decides from that report, never from an agent version. An older collector, a
  monitoring-only collector and a collector outside systemd are refused, and
  Pulse says which it is.
- **Which collector.** Pulse sends a start only to a collector it has
  evidence runs on the guest's own node. All of this must hold. The collector
  is the only agent tied to that node. The node is on the guest's own Proxmox
  connection. The collector carries the node's name, and no other node Pulse
  monitors does. One of the collector's own interfaces holds an address that
  Proxmox itself lists for that node and for no other node. Anything less is
  refused, including a node whose network inventory Pulse cannot read.
  Three things are not evidence: the link Pulse makes between an agent and a
  node on a matching name, the address Pulse reaches the node's API at, which
  can belong to a reverse proxy, and the collector's configured report
  address. This is evidence and not proof of the machine. It cannot rule out
  a machine that Pulse does not monitor as a node, carries the node's name
  and holds one of the node's addresses.
- **What runs.** The same fixed `qm start <vmid>` or `pct start <vmid>` the
  action runner runs, in the same transient systemd unit with the same
  properties. Three things differ: the service the unit is bound to, the
  state directory and the unit's name prefix. All three are the collector's
  own.
- **What does not.** Stop, shutdown and reboot. The server refuses to send
  them on this path and the collector refuses to run them. They still need the
  action runner.
- **APT checks.** The APT check requires a local opt-in on each machine, including after
  upgrading from an agent that checked automatically. The server cannot turn it on.
  Open **Settings > Infrastructure > Package update checks (APT)** for
  the last reported state and local instructions. Only a change on the
  machine can grant or revoke this permission.
  Read-only Linux APT pending-update inspection (`apt-get -s -o Debug::NoLocking=1
  -o Dir::Bin::ischroot=/bin/false upgrade`) is a local monitoring read that runs in the collector without an
  action runner or privilege gain. See
  [local permission for APT checks](UNIFIED_AGENT.md) for the data sent to
  each destination and how to revoke permission.
- **Who decides.** An admin approves every start. There is no automatic
  authorization for it. Pulse's own Proxmox API read decides whether the guest
  is running afterwards. The collector's word is kept as evidence and does not
  confirm the action.

#### Package updates on a command-enabled collector

This needs `v6.12.0` or later on the agent and on the Pulse server.

A collector installs package updates only when the machine itself allows both
command execution and APT checks. It must also run as root as the `pulse-agent`
systemd service, keep durable receipts and have passed the containment probe. It
reports that to Pulse, and Pulse says which part is missing. A monitoring-only
collector still refuses.

- **What runs.** The runner's fixed commands and nothing else: `apt-get update`, the
  simulated upgrade, `dpkg --audit`, and `apt-get -y --no-remove -o
  Dpkg::Options::=--force-confold -o Dir::Bin::ischroot=/bin/false upgrade`, each in the runner's transient systemd
  unit. No package name, option or path comes from Pulse. The package cache
  cleanup stays with the action runner.
- **Looking for updates.** The regular APT check never refreshes package lists.
  They are refreshed only when an admin confirms **Check now** on the **Software
  updates** page, when a confirmed update starts, or in the window of a schedule.
  Whatever a refresh finds is not installed until it has been reviewed, or the
  schedule covers it.
- **LXC containers.** On a Proxmox node the same two permissions also cover the
  running Debian, Devuan and Ubuntu containers on that node. The agent runs the same fixed
  commands in them through `pct exec`. It checks them for updates every 30
  minutes, without refreshing their lists, and reports the same fields as for
  the node. An approval for one container never fits another container or the
  node. Such a command runs in the container without the transient unit's
  sandbox, because `pct exec` has to enter the container.
- **Restarting services.** Where `needrestart` is installed, it restarts the
  services that an update affects, as it does in an unattended upgrade. The agent
  writes `/etc/needrestart/conf.d/pulse-agent.conf` so that its own service is left
  alone until the update is done. If it can't write that file, `needrestart` only
  lists the services.
- **Machines that run Proxmox.** Pulse does not install updates on them. Proxmox
  needs a full upgrade, which can also remove packages.
- **Who decides.** An admin approves an update, or set a schedule for this one
  machine beforehand. The emergency stop and a lock on the resource win over both.
  The agent refuses if the waiting updates are not the ones that were reviewed.
- **No half-finished updates.** Once the install has begun, losing the connection,
  canceling or turning commands off no longer stops it, and the agent does not update itself
  meanwhile. Stopping the `pulse-agent` service on the machine does stop it.
- **What Pulse sees.** What APT printed stays in the agent's own log. Pulse gets a
  fixed reason.

These actions add capabilities to the legacy/full-trust profile. They do not bring
that profile into the typed helper/runner security claim. The collector still
runs as root and still accepts shell commands, and when Pulse is reached over
plain HTTP its command channel is neither encrypted nor signed: the collector
credential crosses it in clear text. These requests add no exposure to a
machine that already accepts a root shell over that channel. Use HTTPS, or the
action runner, where that is not acceptable.

Safe-profile conversion is always deliberate:

```bash
install.sh --safe-profile-inspect ...
install.sh --safe-profile-apply ...
install.sh --safe-profile-rollback ...
```

Inspection makes no changes. Apply snapshots collector/helper files and
identity before switching profiles, and rollback restores that snapshot. The
separately installed action runner is not changed by either operation.
Inspection reports platform support, the current unit user and groups, ambient
capabilities, collector-binary owner and mode, enabled provider flags, helper
and collector-command state, independent runner presence, and the calculated
typed-helper target and degraded Docker/action differences. Apply is supported
only on reviewed standard Linux systemd hosts: it retains the monitoring token
and agent identity, lowers the collector to monitoring-only, removes legacy
sudo/Docker-group/ambient authority, requires collector health, helper socket
health, and declared server registration before commit, and automatically
restores the exact snapshot on failure. Ordinary `--update` preserves the
installed profile and never performs this migration.

The older `--least-privilege` profile without `--enable-privileged-helper`
remains available for compatibility. Its trade-offs are documented below.

On standard Linux systemd hosts, `install.sh --least-privilege` is a supported
alternative to the root profile. It runs the service as a dedicated
`pulse-agent` system user (nologin shell, owning only its state directory, while
the agent binary stays root-owned), joins the `docker` group when Docker
monitoring is enabled so socket reads keep working, and keeps every hardening
directive of the root unit while dropping the LXC-attach ambient capability
grant entirely.

Two optional flags restore the collectors that genuinely need elevation, each
through a sudoers grant limited to the commands below, validated with `visudo`,
and a root-owned wrapper the agent is pointed at via an absolute-path-only
environment override. Because `NoNewPrivileges` blocks `sudo` entirely, a
unit with an active grant sets `NoNewPrivileges=false` while keeping the
remaining hardening; a grantless least-privilege install keeps
`NoNewPrivileges=true`. Choose grants deliberately: each one is a scoped,
auditable widening of the profile.

- `--grant-smart` allows only the `smartctl` program, restoring SMART disk
  health. It does not limit the options: anything that takes over the agent's
  account could also start drive self-tests or change drive settings. To avoid
  that, use the typed-helper profile described [above](#least-privilege-agent-profile)
  instead.
- `--grant-pct` allows exactly `pct list` and `pct df`, restoring Proxmox LXC
  filesystem capacity. The grant deliberately excludes `pct exec`, `start`,
  `stop`, and `enter`, so guest Docker inventory stays a root-profile feature.

What the profile gives up: command execution (`--enable-commands` is refused
and a later server-side enable requires reinstalling the root profile),
`pct exec` guest Docker inventory, and any platform integration that needs
device or socket access you have not granted. Core metrics, mounts, `/proc`
RAID state, hwmon temperatures, and Docker socket reads work without root.
Ungranted collectors fail soft, and the agent reports its privilege profile so
**Settings → Infrastructure → Agent Doctor** shows the service user and active
helpers instead of presenting missing collectors as a fault. Appliance
platforms (TrueNAS, Synology, QNAP, Unraid) and non-systemd init systems keep
the root profile; the installer refuses `--least-privilege` there rather than
silently falling back to root.

`--update` preserves either installed least-privilege profile without the flags
being repeated. Uninstall removes the typed helper socket/service and its
installer credential directory, or the legacy sudoers file and wrappers; the
inert system user is left behind deliberately.

## Supply-Chain Boundary

The agent self-update path is not just "download the latest binary and run it".
Release builds require checksum validation, and when trusted update keys are
embedded they also require an Ed25519 release signature before replacing the
running binary.

The initial installer is different: if you paste and run a shell command as
root, you are granting root to that installer at that moment. Prefer the
release-pinned, signature-verified server installer flow documented in
[README.md](../README.md) and [INSTALL.md](INSTALL.md), then use the agent
install command generated by your own Pulse server.

For the server installer, avoid `latest` when you want a tighter change-control
boundary. Download a specific release tag, verify the `install.sh.sshsig`
signature, and pass that same tag to `bash install.sh --version`. Agent
self-updates still verify checksum headers, and release builds require
signatures when a trusted update key is embedded. When upgrading a Pulse v5
server in place, use `install.sh` from `v6.11.0-beta.3` or later because
v6.9.0–v6.10.0 installers do not recognise v5's `pulse version v5.x.y` output.
See [Upgrading Pulse v5](UPGRADE_v6.md#do-i-need-to-uninstall-pulse-v5-first).

The first automatic hop from an already-installed v5 `pulse-agent` to v6 is
performed by the v5 updater. That updater verifies TLS by default, requires the
server-provided SHA-256 checksum, validates executable magic, enforces the size
limit, and swaps atomically, but it does not yet have the v6 Ed25519 signature
requirement or downloaded-binary `--self-test`. For that migration hop, use
HTTPS or a trusted local network. In high-assurance environments, reinstall the
v6 `pulse-agent` through the signed installer path instead of relying on the
automatic v5-to-v6 first hop over plain HTTP. If the server is running
v6.4.5–v6.10.0, running the generated v6 agent installer directly over an
existing v5 binary hangs at `collector-read-token` and rejects recovered legacy
non-hex tokens. `v6.11.0-beta.3` and later check whether the installed binary
supports those subcommands before running them and read saved token and agent ID
files directly. On earlier v6 servers, follow
[the v5 agent recovery steps](UPGRADE_v6.md#do-i-need-to-uninstall-my-existing-pulse-unified-agents-first).

## Self-Update Security

Before an agent replaces itself, it checks the download in three steps.

### 1. Checksum Verification
The agent verifies a SHA-256 checksum of the downloaded binary. The server must provide
`X-Checksum-Sha256`; updates are rejected if the header is missing or mismatched.

### 2. Signature Verification
Release builds embed trusted Ed25519 update public keys and require
`X-Signature-Ed25519` in addition to the checksum header. Updates are rejected
when the signature is missing or does not verify against the embedded trust
root.

### 3. Pre-Flight Checks
To avoid installing an update that crashes at once and needs manual recovery, `pulse-agent` works in this order:
1. Download new binary.
2. Verify checksum (required).
3. Verify the Ed25519 release signature when trusted update keys are embedded.
4. Validate binary magic (ELF/Mach-O/PE) and size limits (100MB max).
5. Run the downloaded binary with `--self-test`, passing any live token through a short-lived `0600` token file rather than argv.
6. Make executable and swap atomically.

## API Security

- **Token Authentication**: All agent-to-server communication requires a valid API token.
- **TLS**: Use an `https://` Pulse URL. The agent accepts plain HTTP when the server's address is local or private, or when `--allow-plaintext-http` is set, and plain HTTP sends its API token unencrypted.
- **Network Isolation (optional)**: The agent control plane can be served on a dedicated, separately firewalled port. It exposes the bounded report/config, command WebSocket, version, and bootstrap routes needed for the full agent lifecycle, but not the web UI or management API. See [Split-Port Agent Ingest](CONFIGURATION.md#split-port-agent-ingest-network-isolation).
