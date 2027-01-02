# Temperature Monitoring

Pulse collects temperatures exposed by the host's existing drivers. For Linux
hosts, install the Pulse agent on the host (recommended). SSH collection from the
Pulse server is a legacy fallback for hosts without an agent, not a prerequisite.

If you are upgrading from older releases that used `pulse-sensor-proxy`, see the legacy cleanup section below. The sensor proxy is no longer supported in Pulse.

## Recommended: Pulse Agent (Proxmox)

The unified agent runs on each Proxmox host and reports temperatures to Pulse
without storing SSH keys on the Pulse server. First complete the
[private-file preparation](UNIFIED_AGENT.md#private-file-installation-linux-macos-and-nas)
on that host: protect the Pulse agent token, download the installer from your
Pulse server over verified HTTPS, and inspect it. Then use the same Pulse
address and add the Proxmox collector flag:

```bash
bash "$HOME/.config/pulse/agent-install.sh" \
  --url https://pulse.example.com \
  --token-file "$HOME/.config/pulse/agent-token" --enable-proxmox
```

The Pulse agent token is not a Proxmox API token. Keep the secret out of
command arguments and leave command execution disabled for monitoring.

Notes:
- On Linux, the agent reads `sensors -j` when available and supplements missing
  CPU readings from recognised CPU/SoC thermal sysfs sources. `lm-sensors` is
  not required for that fallback; empty output does not mean a temperature of
  zero. Other sensor types need their own supported driver/provider.
- Check the active agent's version, last report and the affected host's reading
  before changing its setup. A current server does not upgrade every agent.
- When a Proxmox host has recent usable agent temperature data, Pulse treats the agent as the source of truth and does not also try SSH temperature collection for that host. SMART-only agent reports on hosts without a CPU sensor chip also count as usable agent temperature data.
- When an NVMe drive reports a 128-bit SMART counter (`media_errors`, `power_on_hours`, `power_cycles`, or `unsafe_shutdowns`) above the 64-bit reporting limit, the agent keeps the drive's SMART temperature, health, wear, and remaining readings instead of dropping the record. Disk Details shows any capped counter as **At or above reporting limit**, and capped media errors still raise `Media errors detected (count at or above reporting limit)`. See [S.M.A.R.T. Disk Health](UNIFIED_AGENT.md#smart-disk-health).
- A temperature is current only while its agent keeps reporting. If the agent goes quiet for 6 times its reporting interval (at least 60 seconds, at most 10 minutes), Pulse stops using its last sensor reading for live views, alerts and History. It then uses a sibling cluster node's reading or the configured SSH fallback when one is available.
- Pulse matches a Proxmox node to its linked Agent ID first and falls back to an unlinked hostname match only when unambiguous across all Proxmox connections. It never borrows sensors from a same-named node on another connection, a linked guest agent, or an agent manually split from that node.

### Proxmox cluster peer sensor collection

On a Linux Proxmox VE cluster host running with `--enable-proxmox`, the unified
agent also discovers online sibling cluster nodes with
`pvesh get /cluster/status --output-format json` and runs `sensors -j` on each
online peer over Proxmox's inter-node root SSH keys. Each of
`/root/.ssh/id_ed25519` and `/root/.ssh/id_rsa` that exists is offered, in that
order, so a peer that trusts only the RSA key used by `pvecm` still accepts the
connection. That collection runs in parallel with an 8-second per-peer
timeout and a 15-second total budget, using `BatchMode=yes`, `ConnectTimeout=5`,
`StrictHostKeyChecking=no`, and `UserKnownHostsFile=/dev/null`.

When a peer read fails, the agent log records a warning naming the peer, its
address, the keys offered, and the reason (`authentication refused`,
`timed out`, or `connection failed`). Repeated failures for the same peer and
reason are logged at debug level for the next hour, and the first successful
read afterwards is logged once as recovered. Output returned by the peer is not
written to the log. A key that ssh cannot use, for example because its file
permissions are too open, does not stop a reading made with the other key.

To keep temperature collection strictly local to each host and stop inter-node
SSH peer reads, pass `--disable-cluster-peer-sensors` or set
`PULSE_DISABLE_CLUSTER_PEER_SENSORS=true` on the agent. That opt-out is local to
the host and cannot be changed by a centralized agent profile. It stops only
cluster-peer discovery and SSH sensor reads while keeping local host, SMART,
Ceph, and Proxmox reporting active.

Pulse uses a sibling's reading only for a Proxmox node that has no fresh agent
temperature of its own. The agent that sent it must still be reporting, and must be
linked to a node that Pulse has confirmed is in the same cluster. An agent that is
not linked to a node never supplies peer temperatures. Sibling readings cover node
temperatures only, not the peer's full sensor list.

### Other Linux sensors and fan readings

The overview's CPU temperature is not the full agent sensor list. On
**Machines**, open the affected machine, expand **Details**, then **Machine →
Show details**, and look for **Thermals**. For a merged Proxmox entry, the
inner section is labelled **Host → Show host** instead. For a linked Proxmox
Backup Server host, open **Proxmox → Backups → Backup Servers**, expand a
datastore row (or the server row itself when it has no datastores), and choose
**Show server** to view its **Thermals** and **Custom Metrics**. This card can
show other temperatures and current fan RPM already present in the agent report.
No SSH setup, driver change or additional permission is needed to open it.

Starting in **v6.12.0**, when the Linux agent reports native hardware sensors
(`sensors.native`), Pulse groups those temperature and fan readings by exact
chip identifier instead of flattening them into a single list. On a Proxmox
node, open the node drawer and expand **Details** to see the **Hardware
sensors** section with one card per chip. On standalone machines and linked PBS
hosts, the **Thermals** card renders the same chip-grouped cards (keeping
duplicate chips separate, disambiguating duplicate channel labels with their
channel name, and showing **Invalid**, **Unavailable**, or **(last known)**
when a sensor reading is unusable or the agent stops reporting) while keeping
GPU, thermal pressure, RAPL power, and SMART disk rows.

With usable `sensors -j` output, the Linux agent also retains positive
non-CPU temperatures below 150 °C and positive fan RPM. Labels combine the
chip type and sensor label: an applesmc `TB0T` reading can appear as
**Applesmc Tb0t**, rather than **Battery**. Interpret chip-specific labels
using that hardware's documentation; Pulse does not identify every sensor's
physical location. A missing row is not a zero reading, and this is not an
inventory of every `hwmon` file: the direct sysfs fallback is CPU/SoC-only.

If two NVMe drives both report **Sensor 1**, older agents can put both
readings under one key. Agents with the same-chip-type fix include the chip
address when multiple chips of that type appear in the same scan. Match
`nvme-pci-c100/sensor_1` to the `nvme-pci-c100` chip in the local output, not
to whichever drive was hotter. The same rule applies to DIMMs and fan
controllers. It affects new readings only. It cannot tell you which chip
produced an old reading stored under the shared key in an external chart.

To alert on individual Linux hardware sensors (such as DDR5 DIMM, VRM, battery,
or motherboard temperatures), open **Alerts → Thresholds → Machines** and use
the **Machine Sensors** section. It lists every usable temperature sensor a
machine reports, plus any sensor with saved settings so a sensor that stops
reporting or belongs to an offline machine stays editable and removable.
**Machine Sensors** has no **Global Defaults** row and no **Alerts** toggle:
unconfigured sensors start **Off** with no default limit, so seeing a reading
in **Thermals** does not mean Pulse will alert on it until you set a limit on
that sensor's row. Saving **Off** clears the threshold, saved overrides show as
**Custom** with a revert action, and a row's delay action opens the alert
intent editor for that sensor.

Fan min/max and choosing a different sensor for the CPU row are not available.
CPU temperature History and the main CPU temperature alert remain CPU readings,
even when other sensors are charted beside them. A battery or DIMM temperature
is not treated as CPU temperature. If a needed reading is absent, use the
[existing-reading guidance](#check-existing-linux-readings-safely), not another
agent install or wider host access.

### Name sensors and keep their history

Choose **Manage sensors** on the **Thermals** card, or beside **Hardware
sensors** in a Proxmox node's drawer. You can give each temperature sensor a
name, such as **Battery** for an applesmc `TB0T`, and tick **History** for up
to six sensors per machine. Saving needs the same access as renaming a machine.

- Chosen sensors are drawn in the **Thermals** history chart beside the CPU.
  Recording starts when you save. Earlier readings are not available. Retention
  and ranges are the same as for other [metrics history](METRICS_HISTORY.md).
- Sensors you do not choose are not recorded, so they use no disk space.
- An invalid or missing reading leaves a gap, not a zero.
- A saved sensor that stops reporting is listed under **Not reported now** and
  keeps its stored history until it expires. It still counts toward the six
  until you untick it. Settings follow the chip and channel, so if Linux gives
  the chip a different address, choose the sensor again.
- Names are also used in new sensor alert messages. **Alerts → Thresholds** and
  reports still use the chip's own label or ID.
- Unticking **History** stops recording and removes the line. Points already
  stored expire as usual, and show again if you tick it before then.

### Check existing Linux readings safely

Use the monitored host's trusted local console, not the Pulse LXC or container.
Do not run `sensors-detect --auto`, bus scans, driver loading or a reboot merely
because Pulse shows no temperature: hardware probing can disrupt a running
host. Any necessary driver setup belongs in that host's normal maintenance
window, following its hardware documentation, not in a diagnostic retry loop.

If `sensors` is already installed, this Bash check reads it once, limits the
command to five seconds (with a two-second forced-stop grace), and saves both
output streams privately. It installs nothing and prints only status and paths:

```bash
(
set -eu
umask 077
command -v sensors >/dev/null || { printf 'sensors is not installed; check the agent sysfs fallback.\n'; exit 1; }
command -v timeout >/dev/null || { printf 'GNU timeout is required for this bounded check.\n'; exit 1; }
result_dir=$(mktemp -d "${TMPDIR:-/tmp}/pulse-temperature.XXXXXX") || exit $?
check_exit=0
timeout --signal=TERM --kill-after=2s 5s sensors -j \
  > "$result_dir/sensors.json" 2> "$result_dir/sensors.err" || check_exit=$?
printf 'Sensor command exit %s; private output in %s\n' "$check_exit" "$result_dir"
exit "$check_exit"
)
```

Inspect those files locally; non-zero exit can accompany partial sensor data,
and exit zero or `{}` does not establish a usable CPU reading. A timeout is a
failed check, not an empty reading or permission to repeat it. Do not post the
whole output: it can identify hardware and disks.

Without usable CPU output, inspect the already exposed sysfs files locally:
pair `/sys/class/thermal/thermal_zone*/type` with its `temp`, or
`/sys/class/hwmon/hwmon*/name` with its `temp1_input`. Values are millidegrees
Celsius: `57000` is **57 °C**. `thermal_zone0` is not necessarily the CPU;
compare the sensor type/name, not just its number. The agent accepts recognised
CPU/SoC names, not every thermal zone as a CPU. Missing, unreadable, invalid or
unsupported readings remain unavailable; do not change permissions or mount
host device trees into a container just to make this check pass.

Compare an existing local reading with the **same host and sensor**, current
Machines value and CPU-temperature History at the corresponding time. CPU/SoC
temperature is not physical-disk SMART temperature. A plausible value for one
sensor does not verify all sensors or historical continuity.

## Windows temperatures

On Windows hosts with an NVIDIA driver, the unified agent uses the driver's
`nvidia-smi` executable to report GPU temperature, utilization, and VRAM
usage. No extra Pulse configuration is required; `nvidia-smi.exe` must be
available on the agent service's `PATH`.

Supported physical disks are read separately through Windows Storage
reliability counters. Missing counters or unsupported devices are simply
omitted.

Windows does not provide a dependable built-in API for CPU or motherboard
temperatures. For those readings, install and run
[LibreHardwareMonitor](https://github.com/LibreHardwareMonitor/LibreHardwareMonitor)
as Administrator, leave its port at `8085`, and enable
**Options → Remote Web Server → Run**. Do not allow inbound network access to
port `8085` in Windows Firewall; Pulse reads only the local
`http://127.0.0.1:8085/data.json` endpoint. Web authentication must be disabled
for this loopback integration.

Pulse accepts only bounded CPU and motherboard Celsius readings from that
endpoint. It ignores LibreHardwareMonitor disk and GPU nodes so the native
Windows Storage and `nvidia-smi` providers remain authoritative. If the helper
is absent or unavailable, the rest of the Windows report is unaffected.

## SSH-Based Collection (Fallback)

Pulse can also collect temperatures by SSHing into each host that does not have usable agent temperature data. The SSH path runs the Pulse sensor wrapper when present, falls back to `sensors -j`, and can fall back again to `/sys/class/thermal/thermal_zone0/temp` when available (for example, on Raspberry Pi).

### Requirements

- SSH connectivity from the Pulse server to each host
- Existing usable sensor data on the host; normally `sensors -j` JSON
- A restricted SSH key entry that only allows the Pulse sensor wrapper

### Setup

1. Generate the node setup command from the UI:
   **Settings -> Infrastructure -> Add infrastructure**, choose **Proxmox VE**, and use the setup guide's **Copy command** button
2. Run the command on each Proxmox host. The setup script can:
   - Create the required API user and permissions
   - Add a restricted SSH key entry for temperature collection
   - Install `lm-sensors` (optional)

The SSH entry added to `authorized_keys` is restricted to the Pulse sensor wrapper, for example:

```text
command="/usr/local/sbin/pulse-sensors",no-port-forwarding,no-X11-forwarding,no-agent-forwarding,no-pty <public-key> # pulse-sensors
```

If you use a non-standard SSH port, set the `SSH_PORT` environment variable on the Pulse server (see `docs/CONFIGURATION.md`). There is no SSH port control in **Settings -> System**.

With [multi-tenant organizations](MULTI_TENANT.md), the SSH key belongs to the Pulse instance, so SSH collection runs only in the **default** organization. Setup scripts generated in other organizations do not offer it. Use the Pulse agent for their hosts.

### Containerized Pulse

Prefer the local agent. Inside a container, Pulse emits the direct-SSH
production-security warning only right before `ssh` actually runs, and only once
per target host. No warning is logged when no SSH key is configured, when host-key
verification refuses the host, or while failure backoff is active. The
`PULSE_DEV_ALLOW_CONTAINER_SSH=true` development override replaces that warning
with an info line in the same place and does not change whether sensor data
exists. Do not mount root SSH keys into the Pulse container or enable a
development override to repair a missing reading.

### Verification

Only for an already configured SSH fallback, use its existing restricted key
and separately verified host-key trust from the Pulse server's account. Do not
accept a new or changed host key merely to obtain a temperature. This Bash
check requests the sensor wrapper once, with the same ten-second overall bound
Pulse uses, a two-second forced-stop grace, and keeps output private:

```bash
(
set -eu
umask 077
command -v timeout >/dev/null || { printf 'GNU timeout is required for this bounded check.\n'; exit 1; }
result_dir=$(mktemp -d "${TMPDIR:-/tmp}/pulse-temperature-ssh.XXXXXX") || exit $?
check_exit=0
timeout --signal=TERM --kill-after=2s 10s \
  ssh -T -i /path/to/pulse-key -o BatchMode=yes -o IdentitiesOnly=yes \
    -o StrictHostKeyChecking=yes -o ConnectTimeout=5 -o ConnectionAttempts=1 \
    -o ServerAliveInterval=5 -o ServerAliveCountMax=1 \
    root@node /usr/local/sbin/pulse-sensors \
    > "$result_dir/wrapper.json" 2> "$result_dir/ssh.err" || check_exit=$?
printf 'SSH command exit %s; private output in %s\n' "$check_exit" "$result_dir"
exit "$check_exit"
)
```

Replace only the key path and node with the configured ones. The forced key
command can ignore the requested command: current wrappers return `sensors`
and `smart` data, while older keys can return bare `sensors -j` JSON. Do not
remove the key restrictions to run another probe, or treat wrapper JSON as a
raw thermal-zone number. An SSH failure, partial output or timeout does not
prove missing hardware. Keep the wrapper output and error private; share only
the exit, relevant redacted error and affected sensor if help is needed.

### Troubleshooting

- If temperatures are unavailable, use the [local reading check](#check-existing-linux-readings-safely) before considering setup changes. An empty reading is not a reason for automatic hardware detection.
- If a physical disk has no temperature and its health shows **Standby**, the disk was asleep when the agent checked. The agent does not wake a sleeping disk, so the temperature and health verdict return the next time the disk is active. Nothing needs changing.
- If a disk temperature looks muted or stops updating, Pulse is showing the last known reading because its agent, Proxmox connection or TrueNAS system stopped reporting. **Stale** or **Stale data** means readings stopped arriving. **Poll failed** means the last read failed. Open the disk to see the error. The old reading is labelled **Last known temperature** and never raises a live **Running Hot** verdict. The disk's temperature and SMART history charts wait until reporting recovers. A **Replace Now** or **Needs Attention** verdict stays visible. Check the source that stopped reporting. The label clears by itself when readings resume. Ages are measured against the Pulse server's clock, so a wrong clock on your computer does not change them.
- If a disk has no temperature and is not in standby, check that `smartctl` is installed and that the agent can run it. Some NAS systems keep `smartctl` outside the service's `PATH`. See [S.M.A.R.T. Disk Health](UNIFIED_AGENT.md#smart-disk-health) for the requirements and the `PULSE_SMARTCTL_PATH` setting.
- If the unified agent is already reporting temperatures for a Proxmox host, SSH collection is not required for that host.
- Ensure the SSH key entry is present and restricted to `/usr/local/sbin/pulse-sensors`.
- SSH temperature reads stop after 10 seconds, or sooner when the Proxmox poll's own time limit is nearer, and are skipped when that poll has already run out of time. A read that ends early leaves the last reading in place for a short while, so one slow read does not blank the temperature. SSH temperature commands also enforce a 1 MiB output limit and strict host-key checks against `~/.ssh/known_hosts_sensors`.
- Repeated hard SSH failures (authentication failure, refusal, or unusable output) back off per host starting at 30 seconds up to 15 minutes. Transient timeouts hold at the 30-second floor, and host-key-scan backoff does not double it.
- Replacing the configured SSH key file on disk clears per-host SSH and host-key backoff automatically on the next poll cycle, so you do not need to restart Pulse or wait out a 15-minute backoff after repairing a key.

## Legacy Cleanup (If Upgrading)

The retired `pulse-sensor-proxy` is separate from the unified agent and the
Pulse server. A server upgrade does not remove it from a Proxmox host. Do not
run cleanup merely because a temperature is missing, or reinstall/re-add a
working connection to retire it.

Pulse v4 also left a timer, `pulse-sensor-proxy-selfheal.timer`, that can
download a Pulse release every five minutes when the proxy is not running.
Running the current agent install command on that Proxmox host removes the timer
and leaves the proxy, container configuration and SSH keys alone. Automatic
agent updates and Pulse server upgrades do not remove it. To stop only the
timer yourself, run this in a root shell on the host:

```bash
systemctl disable --now pulse-sensor-proxy-selfheal.timer
```

**This helper is disruptive maintenance, not a diagnostic or a dry run.** It
stops legacy proxy units, removes their installed files and marked legacy SSH
keys, and edits LXC configurations containing `pulse-sensor-proxy`. It can
**stop and start running LXCs**, including the Pulse container. `--local-only`
prevents cluster SSH; it does not restrict cleanup to one container. Removing
a marked SSH key can also interrupt a legacy temperature-collection path.

Before executing anything, an authorised Proxmox administrator must:

1. Inspect the saved helper and the existing host configuration privately.
   Identify every affected LXC, the proxy units and marked SSH keys, and record
   which services and containers were active. Do not assume a familiar CT name
   or an upgraded Pulse server establishes the cleanup scope.
2. Keep private backups of the affected LXC configurations, authorised-key file,
   proxy installation, configuration and logs. These are recovery material, not
   an issue attachment; do not share tokens, SSH keys or complete host files.
3. Schedule an outage for all affected workloads, not just Pulse. Finish any
   backup, restore or migration first. If an operation's state or the affected
   container set is unknown, stop and resolve it before cleanup. Deliberately
   shut down the affected LXCs through their normal maintenance procedure before
   running the helper; do not rely on its forced stop/start path. Arrange
   independent monitoring while Pulse or its old collection path is unavailable.

Download preparation alone makes no host change. In the Proxmox host's trusted
administrative shell (not inside the Pulse container), save the helper privately.
This refuses an existing target, symlinked configuration directory or
failed/partial download; it does not overwrite an earlier helper or run a
response as a command:

```bash
(
set -eu
umask 077
config_dir="$HOME/.config/pulse"
helper_file="$config_dir/sensor-proxy-uninstall.sh"
if [ -L "$HOME/.config" ] || [ -L "$config_dir" ]; then
  printf 'Refusing a symlinked configuration directory.\n'; exit 1
fi
mkdir -p "$config_dir" || exit $?
chmod 700 "$config_dir" || exit $?
if [ -e "$helper_file" ] || [ -L "$helper_file" ]; then
  printf 'Helper path already exists; inspect it locally before choosing a replacement.\n'; exit 1
fi
download_file=$(mktemp "$config_dir/sensor-cleanup-download.XXXXXX") || exit $?
curl_exit=0
status=$(curl --disable --fail --silent --show-error --proto '=https' \
  --connect-timeout 5 --max-time 60 --output "$download_file" --write-out '%{http_code}' \
  https://raw.githubusercontent.com/rcourtman/Pulse/main/scripts/uninstall-sensor-proxy.sh) || curl_exit=$?
printf 'HTTP %s\n' "$status"
[ "$curl_exit" -eq 0 ] || exit "$curl_exit"
[ "$status" = 200 ] || exit 1
mv -n "$download_file" "$helper_file" || exit $?
[ ! -e "$download_file" ] || exit 1
printf 'Inspect the complete private helper at %s before running it.\n' "$helper_file"
)
```

Stop if preparation or download fails; a temporary response is not the helper.
Curl's local configuration is ignored, redirects are not followed and TLS
verification stays enabled. This is an HTTPS download from the repository's
current main, not a signed release asset. Inspect the complete saved script
and choose the cleanup scope before running it.
Do not pipe a web response into a privileged shell. Only after completing the
maintenance steps above, run the inspected helper in the authorised host shell:

```bash
bash "$HOME/.config/pulse/sensor-proxy-uninstall.sh" --uninstall --local-only
```

This deliberately omits `--purge` and `--remove-proxmox-access`. The default
preserves persisted proxy state, configuration, logs and its service account;
it still removes installed proxy files and marked SSH keys. Purging would
remove recovery evidence, and removing Proxmox access would delete the
`pulse-monitor@pam` API user and its tokens, which a current connection may
still use. Neither is required to stop the retired proxy. Preserve current
monitoring credentials, connections and history; do not re-add nodes or rerun
setup as part of cleanup.

Use `--local-only` separately on each host confirmed to carry the proxy, during
that host's planned maintenance. Omitting it can edit SSH keys on other cluster
nodes; that is **not a cluster-wide uninstall** of their proxy services or
files. Do not broaden the operation or enrol SSH host keys to make cleanup work.

**Verify the actual result before resuming workloads.** The helper suppresses
some service and container-operation errors; exit zero or its completion message
is not proof that cleanup succeeded. Check locally that the legacy proxy and
selfheal units are inactive, the affected live LXC configurations no longer
reference the proxy, and unrelated configuration and SSH access remain intact.
Keep the original output private and stop on a warning, failed check or unknown
state rather than repeating cleanup or adding destructive flags.

Restore only the containers and services recorded active before maintenance,
using their normal deployment procedure, then verify workload liveness and
ordinary Pulse/agent monitoring. A restored temperature alone does not prove
all workloads or monitoring recovered. The helper has no automatic rollback:
if restoration fails, retain the backups and use the administrator's targeted
recovery procedure; do not blindly overwrite cluster configuration or today's
data. Keep preserved proxy evidence until recovery and its normal retention
policy permit disposal.
