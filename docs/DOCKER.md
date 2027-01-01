# 🐳 Docker Guide

Pulse is distributed as an Alpine-based Docker image. Image storage and Pulse's
persistent data are separate; see [image size and disk use](#image-size-and-disk-use).

## 🚀 Quick Start

```bash
docker run -d \
  --name pulse \
  -p 7655:7655 \
  -v pulse_data:/data \
  -e PULSE_DEPLOYMENT_METHOD=docker_run \
  --restart unless-stopped \
  rcourtman/pulse:v6.12.0
```

Open `http://<your-ip>:7655` and paste the setup token this prints:

```bash
docker exec pulse /app/pulse bootstrap-token
```

If the port is taken, change the first number (`-p 8080:7655`) and open that
port instead. Docker has already created the container by then, so run
`docker rm pulse` before the corrected command.

---

## 📦 Docker Compose

Create a `docker-compose.yml` file:

```yaml
services:
  pulse:
    image: ${PULSE_IMAGE:-rcourtman/pulse:v6.12.0}
    container_name: pulse
    restart: unless-stopped
    ports:
      - "7655:7655"
    volumes:
      - pulse_data:/data
    environment:
      - TZ=Europe/London
      - PULSE_DEPLOYMENT_METHOD=docker_compose

volumes:
  pulse_data:
```

Run with `docker compose up -d`, then get the setup token as above.

**Freeze-enabled VM backups:** API-only monitoring can still send QEMU Guest
Agent requests. For an affected installation, follow the
[planned server pause and checked restoration](VM_DISK_MONITORING.md#pause-a-docker-or-compose-server-for-a-planned-backup),
not container recreation or guest-agent probes. Monitoring and alerts are
unavailable while Pulse is stopped; an OK backup alone does not prove recovery.

Leave authentication overrides unset for a new install and complete
[bootstrap-token setup](INSTALL.md#step-1-get-the-token) in your browser. Do not add a
shared example password to the Compose file. If automation must skip setup,
use a private deployment-managed credential source; the
[private Docker authentication file](CONFIGURATION.md#private-docker-authentication-file)
example is for `docker run`, not Compose interpolation.

The `PULSE_IMAGE` variable lets the same compose file run either the public
community image or, for eligible paid customers, the private Pulse Pro image
shown on <https://pulserelay.pro/download.html>.

---

> **Paid Pulse Pro / Relay / legacy customers:** The public `rcourtman/pulse`
> Docker image is the community build. It can accept an activation key, but it
> does not include the private Pulse Pro runtime hooks. Use
> <https://pulserelay.pro/download.html> with your activation key, then run the
> private registry login and `PULSE_IMAGE=license.pulserelay.pro/pulse-pro:<version>`
> compose commands shown there. Those commands require the compose file image
> line to use the `PULSE_IMAGE` variable, as shown above. If your compose file
> hardcodes `image: rcourtman/pulse:...`, replace that line with the variable
> form or with the private image shown on the download page before restarting.

## Image size and disk use

A registry download, a local image and a container's data do not measure the
same storage. Before comparing sizes, keep the exact image reference or digest,
platform (for example, `linux/amd64` or `linux/arm64`), displayed units and the
tool's measurement label together. A mutable tag such as `latest` is not an
immutable comparison, and a multi-platform image index is not one platform's
image.

| Reading | What it measures | What it does not establish |
| --- | --- | --- |
| Registry or pull download size | Usually the compressed layers for the selected platform; cached layers may not need downloading again | The unpacked local image size or space used by Pulse's data |
| Local image size | The image's stored layers, with accounting depending on the Docker version and image store | Exclusive disk use: layers can be shared between images and tags, and some stores retain both compressed and unpacked content |
| Container writable-layer size | Changes made in that container above the image | Mounted volume or bind-mount contents; it is not the image's download size |
| Pulse's mounted `/data` | Persistent configuration, credentials and retained history when the volume or bind mount uses durable storage | Image size (replacing an image does not shrink or back up this data) |

Image layers are retained even when a later layer replaces a file or changes
its ownership. The final visible filesystem can therefore be smaller than the
stored image. Conversely, adding the sizes of several local tags can count
shared layers more than once. Keep **GB** (decimal) and **GiB** (binary), or a
tool's rounded **MB** label, distinct; do not infer a leak or a reduction from
unmatched readings.

Use details already available in your deployment manager. The
[update checks](#-updates) show a narrow, read-only way to identify a container's
configured image and image ID; a Compose file or a pulled tag alone does not
establish which image the container is running. Existing observations are enough
for a report: include the size and its label, image/platform if known, and
whether it concerns the image, writable layer or persistent data. Unknown is
valid; do not pull or build another image, recreate a container or export full
inspect/Compose output just to complete the comparison.

**Do not prune images, delete volumes or clear `/data` to diagnose image size.**
Keep the previous image and consistent data backup needed for
[update recovery](#-updates). An image-layer repair does not reclaim old images,
shrink retained history or establish how much space an installed update will
free. For unexpected ongoing writes or growth, use the separate
[CPU and write-rate checks](TROUBLESHOOTING.md#excessive-cpu-writes-or-database-growth),
without changing retention or restarting to obtain a smaller reading.

## ⚙️ Configuration

Pulse is configured via the UI (`system.json`) with optional environment overrides.

| Variable | Description | Default |
|----------|-------------|---------|
| `TZ` | Timezone | `UTC` |
| `PULSE_AUTH_USER` | Admin Username | *(unset)* |
| `PULSE_AUTH_PASS` | Admin Password | *(unset)* |
| `DISCOVERY_SUBNET` | Custom CIDR to scan | *(auto)* |
| `ALLOWED_ORIGINS` | CORS allowed origin (`*` or a single origin). Empty = same-origin only. | *(unset)* |
| `LOG_LEVEL` | Log verbosity (`debug`, `info`, `warn`, `error`) | `info` |
| `PULSE_DISABLE_DOCKER_UPDATE_ACTIONS` | Disable container image-update actions; does not disable start/stop/restart | `false` |
| `PULSE_METRICS_DB_PATH` | Optional path for only `metrics.db`; keep it on persistent storage | `/data/metrics.db` |
| `PULSE_METRICS_ROLLUP_INTERVAL` | Metrics aggregation cadence; minimum 5 minutes | `15m` |

> **Tip**: Set `LOG_LEVEL=warn` to reduce log volume while still capturing important events.
> **Note**: API tokens are managed in the UI and stored in `api_tokens.json`.
> **Note**: Plain text values in `PULSE_AUTH_PASS` are hashed for authentication
> at startup, but remain in the container environment and deployment file.
> Docker administrators can read those values. Prefer bootstrap setup; never
> share full `docker inspect` or resolved Compose output.

**Keep metric history on persistent storage as well as `/data`.** Moving
`metrics.db` to tmpfs trades away retained observations; it does not repair
excessive writes. A custom container path also needs its own persistent volume
or bind mount: setting `PULSE_METRICS_DB_PATH` alone does not create one, and
recreating the container discards an unmounted writable-layer store.

If writes or disk use are unexpected, start with the
[bounded performance checks](TROUBLESHOOTING.md#excessive-cpu-writes-or-database-growth),
not a storage change. For an existing override or history lost after recreation,
see [metrics storage checks](METRICS_HISTORY.md#advanced-disk-write-tuning).
Do not restart, recreate the container, clear history or change retention just
to diagnose it; preserve the original store and current deployment.

### Healthcheck and resource sizing

Add this healthcheck to your **existing** `pulse` service; it is not a complete
Compose file. Preserve the image, persistent data mount, network and other
settings. Docker marks health failures as unhealthy; a healthcheck alone does
not restart the container or prove that monitored workloads are healthy.

```yaml
services:
  pulse:
    healthcheck:
      test: ["CMD", "wget", "--spider", "-q", "http://localhost:7655/api/health"]
      interval: 30s
      timeout: 10s
      retries: 3
```

**There is no universal CPU or memory limit for Pulse.** This example does not
set one, and is not an instruction to remove an existing limit. Keep your
deployment's current resource policy while investigating a problem. An
undersized memory limit can cause an out-of-memory kill; a tight CPU quota can
delay polling and notification delivery. Neither repairs an increased baseline.

Choose limits from already available container readings during normal steady
and busy periods, leaving headroom for the workload. Pulse process RSS is only
part of the container's accounted memory, not a safe container limit by itself.
Use the [bounded Docker statistics](TROUBLESHOOTING.md#excessive-cpu-writes-or-database-growth)
and [memory interpretation](TROUBLESHOOTING.md#memory-use-keeps-growing) if help
is needed; an existing screenshot or unavailable reading is valid evidence.
Do not restart, induce load, shorten retention or slow polling just to size the
container or lower a reading. A higher steady baseline with unchanged monitoring
is worth reporting, even when memory no longer grows.

---

## Name a Docker host in Pulse

Two servers can report the same hostname, or one that says little. From
`v6.12.0`, to give a host its own name, open the **Docker** page, open the host's row, choose
**Manage**, type a name and select **Save name**. This needs an administrator
account that can manage Docker.

- The Docker page then uses that name in its host lists, filters and sorting.
  Search finds the host by either name.
- The name is kept in Pulse. It stays after agent reports and Pulse restarts,
  and nothing changes on the host.
- Links to the host keep working.
- Two hosts with the same name also show something that tells them apart, such
  as the hostname.
- Other pages and alerts can still show the reported name.

**Use hostname** removes the saved name and shows the reported one again.

## Runtime and container alert scopes

In **Docker → Overview**, select **Active alerts** above the container list
to see containers with open alerts. You can combine it with a host, search,
or health filter. Each affected row shows the most severe alert and how many
others are open. A container can pass its Docker health check while Pulse
has an active memory or CPU alert. Expand the row to read the alerts.

In **Alerts → Thresholds → Docker**, runtime connectivity, per-container alert
rules and machine maintenance have different scopes. Turning off one check
is not a blanket mute for everything on that machine.

- **Offline Alerts** in the **Container Runtimes** table controls that
  runtime's connectivity alert. It does **not** turn off alerts for its containers. The runtime row's general
  **Alerts** switch is not a runtime-and-children control; do not rely on it
  to mute the containers below it.
- **One container's Alerts → Off** disables that container's threshold alerts,
  including state, health and resource checks. Find the container under the
  intended runtime/host group, not by name alone, then save the settings and
  check the saved row. Other containers and the machine keep their own rules.
  Turning off only the container's **Offline Alerts** leaves its other checks
  enabled. Neither setting stops collection or hides readings. The same
  control sets a warning or critical level for that container, and the
  defaults row sets the level for every container without its own.
- **Machine maintenance** has a different scope. On a unified-agent host, the
  runtime's **Manage** controls apply to the machine too. A window covering
  the machine and its descendants also suppresses wanted machine alerts, not
  just Docker alerts. It is not equivalent to muting one runtime and its
  containers while
  keeping the machine monitored. Global or platform-wide Off controls also
  affect more than one runtime; do not use them for that narrower job.

There is no single switch for both a runtime and its containers. If your
version does not have the [container group mute](#mute-all-containers-on-one-runtime),
turn off alerts for each unwanted container separately and, if wanted, turn off the
runtime's **Offline Alerts**. Review the settings of containers added later.
Keep wanted machine and other-runtime alerts enabled.

Use existing alert details to distinguish the runtime, container and machine;
do not stop a workload, induce an alert or send another Test to check a mute.
Already queued messages can reflect earlier settings: changing a rule is not
queue cancellation or proof of recovery. For those messages, use
[ordinary notification checks](TROUBLESHOOTING.md#test-succeeds-but-real-alerts-are-missing).
Patrol findings are separate from threshold alerts; see
[metric Off and Patrol](FAQ.md#can-i-disable-alerts-for-specific-metrics).

### Mute all containers on one runtime

In **Alerts → Thresholds → Docker → Container Runtimes**, look for
**Mute current and future containers**. Tick the intended runtime, select
**Save Changes**, then reopen the settings and check that the same runtime
is still ticked. This covers containers already there and ones added later.
Other runtimes, machine alerts, Swarm services and endpoint checks keep their
own settings. Monitoring continues.

Turn off the runtime's **Offline Alerts** too if you also want to stop its
disconnection alerts. To resume the container rules, untick the
runtime and save. Containers you set to **Off** individually stay off.

### A finished job is not an offline container

A container that ran for under an hour, exited with code 0 and that Docker will
not restart (restart policy `no` or `on-failure`) has finished, like a
migration or an init step, and raises no offline alert. A crash, an
out-of-memory kill, a stopped container with `always` or `unless-stopped`, and
a container that ran for longer before it stopped still alert. Give a
long-running service a restart policy such as `unless-stopped`, and Pulse
alerts whenever it is stopped. A container you have given its own **Offline
Alerts** level, Warn or Crit, alerts whenever it is not running, finished or
not. An agent that does not yet report the restart policy keeps the old
behaviour until it updates.

### Why a health check is failing

When Docker marks a container unhealthy, Pulse says why its last health check
failed: connection refused, timed out, name not resolved, an HTTP status such
as 503, TLS error (which includes certificate problems), or command not found
when the check's own command is missing from the container. The reason is in
the alert, in the container's **Health check** row and in the State tooltip. A
check whose output names none of these shows its exit code.

The agent works this out on the host and sends only the reason. The check's
output and its command never leave the host. An agent that does not yet report
the reason shows "Failing" until it updates.

## Follow a Compose container’s logs

In **Docker → Applications**, select the runtime and Compose project, open
**Live container logs**, choose a container and select **Follow logs**. An
organization administrator (or an API token with `docker:manage` or `*`) in a
non-read-only session can read the latest 30 lines again at each agent report.
Closing the panel or choosing **Stop following** clears the displayed lines.
Read-only, demo, non-admin, and unscoped token sessions cannot follow live logs
and see `"Live reads require an administrator session on your Pulse instance."`
instead.

To allow these reads, set `PULSE_ENABLE_LIVE_LOGS=true` in the Docker agent’s
service environment and restart it. For a manually launched agent, use
`--enable-live-logs`. This option works with monitoring-only installs that read
the Docker daemon directly. The primary Pulse server receives the selected
container’s tail only while a reader is waiting. The agent masks and limits log
text before sending it. Masking can miss secrets. Enable this only where the
operator may read application logs. The server keeps each result in memory
until the waiting request finishes.

## The last log lines of a failed container

Pulse can show the last lines a container logged before it failed, in the
container's details under **Last log lines**. That is what `docker logs` would
show you, without a shell on the host. It is off unless you turn it on, on
each host, because log text leaves the host:

| | |
| --- | --- |
| New host | In **Settings → Infrastructure → Install on a host**, select **Send the last log lines of a failed container** before you copy the install command. |
| Host that already has the agent | Run its installer again with `--update --enable-failure-logs`, which keeps its other settings. |
| Turn it off again | Run its installer again with `--update --disable-failure-logs`. |
| Windows | Set `$env:PULSE_ENABLE_FAILURE_LOGS` to `"true"` or `"false"` before the install command. |
| Agent you run yourself | Pass `--enable-failure-logs` or set `PULSE_ENABLE_FAILURE_LOGS=true`. |

An agent update keeps your choice. The checkbox only changes the command you
copy: nothing in Pulse can turn this on for a host that is already installed.

What the agent sends, and when:

| | |
| --- | --- |
| Which containers | Only one that has failed: it exited with an error, was killed for running out of memory, is being restarted by Docker, or is running with a failing health check. Never a healthy container or one you stopped cleanly. |
| How much | At most the last 30 lines and 4 KB, read once per failure. |
| Masking | Passwords, tokens, keys and credentials in URLs are masked on the host. |

Masking looks for known shapes. A secret printed in a shape it does not know
will get through, so leave this off on a host whose containers log secrets.

Where the lines go once Pulse has them:

| | |
| --- | --- |
| In Pulse | Anyone who can see that container can read them. They are dropped when the container recovers or is removed. |
| AI | If Pulse Patrol or the Assistant looks at the container, the lines are sent to your AI provider with the rest of what it reads, and stay in that run's saved record. |
| Alerts | Pulse does not put them in an alert. Patrol can quote from them in a finding, and a finding can be sent as a notification. |

## Container CPU readings

Pulse shows container CPU as a share of the **Docker/Podman host's total CPU
capacity**: 100% means all its logical CPUs. `docker stats` and `podman stats`
normally use **100% for one logical CPU**, so their readings can exceed 100%.
For that scale, divide the stats percentage by the CPU count reported for the
runtime host to compare it with Pulse.

If the engine runs inside a VM, use that VM's logical CPUs, not the physical
Proxmox host's CPUs. Pulse's percentage is not utilisation of the container's
own CPU quota or cpuset. If the reported CPU count differs from your configured
VM size, retain both in the comparison rather than guessing a divisor.

| Example host logical CPUs | Stats CPU | Pulse CPU before display rounding |
| --- | --- | --- |
| 4 | 240% | 60% |
| 6 | 16.52% | About 2.75% |
| 6 | 1.04% | About 0.17% |

These are examples, not an assumption about your host. A smaller Pulse value
alone does not establish a collection fault. Whole-percent table labels,
including those in **v6.5.0-rc.1**, can display a fractional reading below 0.5%
as 0%. Use **CPU History** rather than the rounded label; display rounding does
not change stored readings or the values used by CPU alert evaluation. A dash
or missing History is unavailable data, not a measured zero.

For a useful comparison:

1. Match the same container on the same runtime host. Compare a similar time
   interval in CPU History with `docker stats` or `podman stats`; separate
   sampling intervals can legitimately differ.
2. Apply the reported host CPU count only to a stats reading on the per-CPU
   scale. Do not divide Pulse History again, or compare with an average since
   container start as though it were a recent interval.
3. Check that observation times and History points advance during ordinary
   monitoring. A connection marked Active does not prove fresh CPU samples.
4. If the normalised readings still disagree, or History stops advancing,
   report the server and agent versions, reported CPU count, sample times and
   bounded readings. Do not restart workloads, create CPU load, lower alert
   thresholds or export diagnostics just to make this comparison.

CPU alerts use the same host-capacity scale, with the configured thresholds,
duration and suppression rules. Non-zero History proves a collected reading,
not that an alert should fire or that its notification was delivered. If a
normal workload already demonstrates an alert problem, retain the reading,
threshold, duration and observed result; no forced alert test is needed. See
[safe performance measurements](TROUBLESHOOTING.md#excessive-cpu-writes-or-database-growth)
when measuring the Pulse server itself rather than a monitored container.

---

## 🔄 Updates

**Check the data mount first.** If Pulse stores data in the container or on
a memory mount such as `tmpfs`, [preserve the complete data directory](AUTO_UPDATE.md#docker)
before replacing anything. Stopping a container with a memory mount or
automatic removal on exit can erase the only copy.

These steps update the Pulse server, not the containers it monitors. Record the
current image and take a consistent private backup of the mounted Pulse data
before changing it. Keep the previous image and data backup for recovery; do
not delete volumes.

```bash
docker inspect pulse --format '{{.Config.Image}} {{.Image}}'
```

Run commands from the original Compose project directory. First set the exact
target in your Compose `image:` line, or persist `PULSE_IMAGE` in the project's
`.env` if the file uses `image: ${PULSE_IMAGE:-rcourtman/pulse:vX.Y.Z}`.
Setting `PULSE_IMAGE` has no effect on a hardcoded image line. Community uses
`rcourtman/pulse:vX.Y.Z`; paid Pro installs must keep the private image and
existing registry login from <https://pulserelay.pro/download.html>. Do not
replace Pro with the Community image or post registry credentials.

For the `pulse` service in the examples above:

```bash
(
set -e
docker compose pull pulse
docker compose up -d --no-deps pulse
)
```

If pulling fails, stop rather than recreating with an unverified or old image.
Pulling a different tag alone does not update your configured image. There is
no need to bring the whole Compose project down. Use your actual service and
container names if they differ; legacy `docker-compose` users can substitute
that command name.

For `docker run` or an app UI, change the image in the saved deployment.
Recreate with the same data mount, ports and settings. Do not start a second
Pulse on that data. Check the running image again, Pulse's displayed version
and service health. For Pro, [confirm its exact image](#check-the-running-pro-image).
See [rollback and backup scope](AUTO_UPDATE.md#rollback) before reverting:
an image change alone does not undo data migrations.

---

## 🔄 Docker / Podman Updates

These actions update **monitored containers**, not the Pulse server. Pulse can
detect image updates without command execution; applying an update requires a
separately enabled command channel and administrator review. Leave command
execution disabled when you only need monitoring.

### Before updating a workload

- Plan for downtime: a running container is stopped and replaced, not updated
  in place. Check the application's upgrade and data-migration requirements.
- Take an independent, consistent backup of its application data, including
  volumes and bind mounts, using the application's backup procedure. The
  renamed old container is **not a backup of mounted data**: the replacement
  uses those same mounts and can change their contents.
- Keep the previous image identity and your deployment definition privately.
  For Compose, Yacht or another deployment manager, prefer that manager's
  update procedure so its saved definition records the intended image. Pulse's
  recreation does not edit your Compose file or manager's desired state.
- Do not use an update as a diagnostic test or start another container against
  the same writable data to check a failure.

### How It Works

1. **Update Detection**: The agent compares the running image's registry digests with a registry tag lookup for the host's platform; that lookup can be cached
2. **Visual Indicator**: Containers with available updates show a blue upward arrow icon
3. **Reviewed Update**: Review the target and approve the action, then verify the application yourself

### Reading an update indicator

An update arrow is an image comparison, not an installation result or an
application health check. Digests identify content; a difference alone does
not establish which image is newer.

**A recent check need not be a fresh registry lookup.** Successful registry
lookups are cached for up to six hours. A cached comparison keeps the timestamp
of that registry lookup instead of advancing to the current time.
The host's **Last checked** is the newest container-check time, not proof that
every container was checked. Reloading the page does not refresh the agent's
registry cache. A missing result or a check error is unknown, not evidence
that the image is up to date.

Keep three different identities separate:

- A tag such as `latest` is a mutable name. The same tag text can refer to
  different images before and after an update.
- The container's local **ImageID** identifies the image it actually uses,
  not a registry manifest. Do not compare it directly with `latestDigest`.
- A multi-platform tag's top-level index and its platform-specific manifest
  have different digests. Compare the same repository, tag, platform and
  manifest layer; different digest types do not by themselves prove an update.

**If an update indicator returns after recreation, do not repeat the update
just to clear it.** Reconcile the existing action receipt, your deployment
manager's recorded running image and the application's ordinary health first.
Use the [read-only workload state checks](#action-was-sent-or-its-outcome-is-unknown)
when an action's outcome is uncertain; they do not pull or recreate anything.
Do not restart or reinstall the agent, broaden a token, disable TLS verification
or delete images or volumes to test the indicator. Keep full inspections,
environments and registry credentials private.

### Updating a Container

1. Open **Docker → Overview** (`/docker/overview`) and find the host and container
2. Look for containers with a blue update arrow (⬆️). When the **Updates** column is visible and shows a confirmed update without a check error (`v6.12.0`+), Pulse suppresses the duplicate update warning beside the container name so the update appears once in the table row. Active alert filters and the container drawer still keep every matched alert.
3. Click the update button and approve the action in the review dialog (admin approval required). If the server refuses the review request (`v6.12.0`+), the button shows the refusal explanation immediately in its tooltip without needing a second hover.
4. Pulse attempts to:
   - Pull the latest image (and require a resolved image ID in `v6.12.0`+)
   - Recheck the live daemon before stopping the original container (`v6.12.0`+): a late shared-network client stops with `docker_network_shared`, and a rename, restart, or changed running state stops with `target_state_changed`
   - Stop the current container if it was running, giving it its own stop timeout to shut down (at least 30 seconds, at most five minutes)
   - Rename the original container with the `_pulse_backup_` suffix
   - Recreate the container from its current inspected configuration, reusing its data mounts, and verify the replacement's image ID matches the pulled image before startup (`v6.12.0`+)
   - Start it only if the original was running, then perform a short runtime check
   - Schedule removal of the renamed old container after a successful update

Afterwards, check the actual image, container state, application readiness and
data through your normal administration tools. A successful action is not an
end-to-end application or data-integrity test.

### Batch Updates

Updates run as reviewed per-container actions, so there is currently no bulk update flow: update each container individually with its own update button.

In the Docker host drawer, **Check updates** requires a non-read-only organization-admin session or an API token with `docker:manage` (or `*`). Non-admin viewers, read-only/demo sessions, and tokens without `docker:manage` still see host facts and update counts, but the action buttons are hidden. In read-only or demo sessions, per-container **Update** buttons are also hidden while update status badges remain visible.

### Safety Features

- **Temporary old container**: the `_pulse_backup_` name retains the old
  container, not a separate copy of its volumes or bind mounts. Current agents
  schedule removal **five minutes after a successful update**, and periodic
  cleanup also removes stale backup containers after 15 minutes. In `v6.12.0`+,
  both delayed and periodic cleanup re-inspect the exact container ID without
  force and keep the backup if it was renamed, started after the update, is
  running, or cannot be safely identified beside a healthy replacement. Do not
  rely on a 15-minute recovery window or on a remaining container as a durable
  backup.
- **Best-effort rollback**: when recreation, replacement image verification
  before startup (`v6.12.0`+), network attachment or the early runtime check
  fails, Pulse attempts to restore the original name (by the original container
  ID in `v6.12.0`+) and running state. Removal, rename or restart can fail too.
  A failed banner does not prove that the original container is running or that
  no change occurred.
- **Interrupted update** (`v6.12.0`+): if the agent or the host stops halfway,
  the agent puts the original container back under its name and starts it the
  next time the agent starts, unless the replacement is already running.
- **Limited verification**: a running replacement is watched for about 20
  seconds, or up to a few minutes while its healthcheck is `starting`. It is
  rejected if stopped, restarting over and over or explicitly unhealthy.
  A registered Compose service is only checked once to be running. In a
  shared-network group, a running container with a healthcheck must report
  healthy.
  A missing healthcheck or a `starting` health status is not proof that the
  application is ready.
- **Inspected configuration**: Pulse reuses container settings and mounts; it
  does not reconcile your deployment manager or roll back application data
  migrations. Verify networks, ports, mounts and the application after the change.
- **Shared-network containers** (`v6.12.0`+): if another container on the same
  host (including a stopped sibling) uses a container's network via
  `network_mode: container:...` or Compose `service:...`, Pulse does not offer a
  direct in-place update for the network-provider container. Replacing it alone
  would disconnect its clients. In **Docker → Overview** and the container
  drawer's **Image update** row, Pulse shows a **Manual** badge and names the
  dependent containers that must be recreated with it. The agent also runs a
  live preflight check (`docker_network_shared`) before pulling and again after
  the pull before stopping the container in case a dependent appeared after
  planning or during a slow pull. Update the network provider on the host (for
  example with `docker compose up -d` for the stack) and recreate the dependent
  containers against its new network. Container start, stop and restart controls
  remain available.

If the result is failed or uncertain, **check the current state before retrying**.
Retain the action error and time, old/new container and image identities, and
any rollback error. Inspect these locally; do not post full `docker inspect`
output, environments or registry credentials. Do not delete the old container
or volumes to clear a warning. Recover through the application's and deployment
manager's procedures using a verified matching data backup where required;
returning to the old image alone does not undo a data migration.

### Check a failed or pending workload update

Start with the **existing error and action stage**, not another click on Update:

- **Commands not enabled:** “Commands are not enabled on the Pulse agent on …”
  means that host's agent was installed for monitoring only. Nothing is
  disconnected. See [Commands are not enabled on this agent](#commands-are-not-enabled-on-this-agent).
- **Planning refused:** “Docker / Podman command agent is not connected” on the
  planning request means Pulse could not find a matching admitted live command
  channel and refused that plan before dispatch. The planning response can be
  HTTP 409, but 409 alone has other causes. This does **not** establish what an
  earlier action did; use the command-channel checks below for this refusal.
- **Action sent, receipt pending:** “The action was sent once” or a pending
  durable receipt means the outcome is uncertain, even beside a failed banner.
  Use the existing receipt and workload-state checks below, without dispatching
  another update.
- **Stage unknown:** a failed banner alone does not tell you whether the update
  ran. Retain that uncertainty; do not assume nothing changed or repeat the
  action to find out. Use existing observations where safe.

#### Commands are not enabled on this agent

This is a setting, not a fault. The agent on that host is connected and
reporting. It was installed for monitoring only, so Pulse cannot start, stop,
restart or update its containers, and Pulse Patrol cannot read logs there.

Pulse cannot turn commands on from the server. The agent keeps that choice on
its own host. To allow them:

1. Open **Settings → Infrastructure** and choose **Manage** on the host.
2. Select **Get install command**.
3. Run it on that host with **Allow Pulse to run commands on this host** ticked.

Allowing commands is a trust decision. The
[agent privilege model](AGENT_SECURITY.md#agent-privilege-model) explains what
it grants. Staying monitoring-only is supported: keep managing the workload
with your usual Docker or Podman tool.

“Command agent is not connected” is the other case. There commands are enabled
on the agent and its command connection is down.

#### Command agent is not connected

Open **Settings → Infrastructure → Agent Doctor**, expand the **affected Docker
host**, and inspect the existing **Privilege** wording. This is the agent for
the workload, not necessarily the host running Pulse. `commands monitoring-only`
describes a local command ceiling; `commands command-capable` and `credential
grants exec` describe local authority and credential scope, **not a connected
session**. A missing Privilege line is unknown, not proof that commands are off.
Fresh monitoring or an available image update does not prove command transport.

`root` identifies the collector's OS user, not its server-side permission.
`commands legacy` identifies an older, unmarked compatibility profile; it does
not establish that commands are enabled. `monitoring credential` means the
known collector credential has no execution scope and cannot authenticate the
legacy command channel. Do not add execution rights to that token as a repair.

Inspect **Action runner** separately. `Credential not issued` and `Runner not
connected` describe the separate typed runner, not monitoring health. An absent
runner alone does not rule out an authorised legacy command connection. If
**Safe collector not confirmed** is shown, that is not proof of a broken
collector or permission to convert it merely to clear the update error.

For a command-enabled, execution-scoped legacy connection, follow the existing
[command-channel connection and admission checks](UNIFIED_AGENT.md#commands-enabled-but-remote-control-blocked).
A monitoring-only setup is intentional when you only need readings and update
detection; do not enable commands, broaden a token, change Proxmox permissions
or loosen TLS merely to diagnose the refusal. Keep saved identity and credentials
intact; do not reinstall or retry the workload update as a connection test.

You can keep working monitoring and manage any needed update through your usual
Docker or Podman administration tool, after checking the workload's existing
image/state and recovery path. Deliberately opting into Pulse-managed changes
is a separate trust decision: the
[agent privilege model](AGENT_SECURITY.md#agent-privilege-model) explains the
combined command profile behind **Allow Pulse to run commands on this host**, and the
[least-privilege profile](AGENT_SECURITY.md#least-privilege-agent-profile)
describes the supported separate runner. Neither is a diagnostic prerequisite;
do not change a working profile just to obtain evidence.

For help, retain the original error, time and stage plus the existing command
authority/scope and Action runner wording, or say it is unavailable. If relevant,
say whether command execution was deliberately selected at installation;
unknown is valid. Share only those distinctions, not a full Agent Doctor report,
token hint, agent ID or service configuration.
The connection refusal does not settle an earlier missing receipt.

#### Action was sent or its outcome is unknown

Use your normal Docker administration shell **on the host running the affected
container**, not a shell inside Pulse or on an unrelated Proxmox host. Use the
same Docker context as that workload; do not change socket permissions or enable
agent commands just to inspect it.

List container names, including stopped containers, without dumping their
configuration:

```bash
docker ps -a --format '{{.Names}}'
```

Replace `affected-container` with the original workload name (not `pulse` unless
Pulse itself was the target), then read only its state and image identity:

```bash
container='affected-container'
docker inspect --type container --format 'State={{.State.Status}} ImageRef={{.Config.Image}} ImageID={{.Image}} Started={{.State.StartedAt}}' "$container"
```

`State` says whether the container is running, stopped or restarting. `ImageRef`
is its configured image reference; a tag such as `latest` can stay unchanged
after an update. `ImageID` identifies the actual local image used by this
container: compare it with your privately recorded pre-update image or the
intended image in your deployment manager. It is not a registry manifest digest,
so do not compare it directly with Pulse's latest-registry digest. `Started` is
only a start time, not proof of an image update or application readiness. If the
old identity was not recorded, these readings alone cannot establish whether
the image changed.

If inspection fails or the original name is missing, retain that error and the
name listing locally; the workload may have been renamed during the attempt.
Do not start, rename, delete or update anything to make the check succeed.
Check the application's ordinary UI or health endpoint separately; a running
container is not proof that its application or data is healthy.

In Pulse, reopen that container's **Review action** and use **Check for receipt**
when available. This re-reads the existing action; it does not send another
container update. If the receipt is still missing, leave the update alone until
the actual workload state and recovery path are reconciled. For help, share only
the relevant state, receipt status and a redacted error, not the full inspection,
other container names, environments or registry credentials.

### Requirements

- **Unified agent** running on the Docker host with Docker monitoring enabled
- **Command execution enabled** on the agent (`--enable-commands` or `PULSE_ENABLE_COMMANDS=true`) — updates run as reviewed actions through the agent's command channel, the same as [container lifecycle actions](#️-container-lifecycle-actions), and share their requirements and limitations (admin approval, authorization-plugin block)
- Agent must have Docker socket access (`/var/run/docker.sock`)
- Registry must be accessible for update detection (public registries work automatically)

### Registry proxy settings

From `v6.12.0`, image update checks use `HTTP_PROXY`, `HTTPS_PROXY` and
`NO_PROXY` from the Pulse Agent process environment. Earlier agents ignore them
and contact registries directly. Set them on the agent service or container.
Use `NO_PROXY` for registry endpoints that the agent should reach directly.
Docker or Podman manages the proxy settings for image pulls separately.

### Private Registries

Private-image update detection runs on the monitored host's unified agent,
not on the Pulse server. It uses the login visible to that agent process;
a successful pull in another user's shell does not prove the agent can
authenticate. Detection does not require enabling command execution.

**Registry checks use HTTPS by default.** The agent contacts the registry
directly over HTTPS, and Docker's `insecure-registries` setting does not apply.
A successful Docker pull from an HTTP-only registry does not mean Pulse's
update check can reach it. Pulse never retries a failed HTTPS check over HTTP.

If the existing error says `http: server gave HTTP response to HTTPS client`,
the selected endpoint is serving HTTP where the checker expects TLS. This is
not evidence of a missing login; changing registry credentials or adding them
to the Pulse server will not repair that protocol mismatch. The recommended
fix is an HTTPS registry endpoint, directly or through a TLS reverse proxy,
with a certificate trusted by the agent. Do not disable TLS verification.

**Allowing plain HTTP for one registry:** if a registry on a network you trust
cannot offer HTTPS, name it on the agent with
`--docker-http-registry registry.lan:5000` (repeatable) or
`PULSE_DOCKER_HTTP_REGISTRIES=registry.lan:5000,nas.lan:5000`, then restart the
agent. Every other registry stays on HTTPS.

- Write the registry exactly as it appears in the image name, including any
  port. Schemes, paths, wildcards and network ranges are ignored with a warning
  in the agent log. Docker Hub, `ghcr.io` and the Pulse Pro registry cannot be
  listed.
- **A saved login for a listed registry is sent in clear text**, so anyone on
  the network path can read it, including any proxy the agent uses. Update
  results could also be altered on the way. To check without any login, set
  `PULSE_DISABLE_REGISTRY_CREDENTIALS=true`, which applies to every registry.
- An agent update keeps the flag. To use the variable with a systemd service,
  add it with `sudo systemctl edit pulse-agent`, because an update rewrites the
  main service file. Use the variable for an IPv6 address. For a containerised
  agent, add it to the container's environment.
- If the registry uses a separate plain-HTTP token service, list that host too.
- A redirect to plain HTTP is refused unless the check started over HTTP and
  the target is also listed.
- This is set only on the agent's host, not from the Pulse server or a profile.
  It affects update checks only. Docker or Podman still decides how images are
  pulled.

**Native agent:** use its actual service account, home and service environment.
Root and least-privilege installations can use different accounts. Log in
interactively in the intended account and environment:

```bash
docker login registry.example.com
```

Use `sudo docker login` only for an agent that actually runs as root. Do not
switch the agent to root or make credentials world-readable to fix detection.
Use a dedicated pull-only registry account where the registry supports one.

The agent looks for credentials in these files, in order, using the first
usable login for the registry:

- `REGISTRY_AUTH_FILE`: an explicit Docker/Podman authentication file.
- `DOCKER_CONFIG`: a directory containing `config.json`, when set.
- `$HOME/.docker/config.json`: the agent process's home, not your interactive
  user's home.
- `$XDG_RUNTIME_DIR/containers/auth.json`: Podman's runtime login, when
  `XDG_RUNTIME_DIR` is set.

Docker `auths`, per-registry `credHelpers` and global `credsStore` are supported.
A configured credential helper needs its helper binary and its backing store
accessible in the agent's runtime, not just `config.json`.

**Containerised agent:** Docker socket access does not expose the host's login
files. Any credential file must be visible in the container's filesystem and
readable by its agent user. If supplying a dedicated authentication file, mount
only that file read-only and set `REGISTRY_AUTH_FILE` in the agent environment
to its container path. A read-only mount still lets the agent read its secrets.
Do not mount an entire home directory or copy logins into the Pulse server.
A helper-backed host login also needs the helper and backing store; mounting
`config.json` alone is not enough.

Credentials are sent directly to the registry or its authentication endpoint,
not reported to the Pulse server. Credential lookups are cached for up to
five minutes, including missing logins; a changed login may not be picked up
until the next ordinary scheduled check. Successful detection is not proof
that a workload update can pull or recreate the container: that is a separate
[reviewed action](#️-container-lifecycle-actions).

**“Check failed” is not evidence that the image is up to date.** Read its existing
short error before changing credentials: an authentication failure and a TLS or
network failure need different remedies. Do not disable TLS verification.
For help, give the agent version, native/container deployment and that short
error with registry/image names removed. Never share login files, helper output,
passwords or tokens.

To keep detection anonymous-only, set `PULSE_DISABLE_REGISTRY_CREDENTIALS=true`
(or pass `--disable-registry-credentials`) on the agent: no credential-file reads
or helper execution. Private images requiring authentication will then fail
the check rather than report a fabricated result.

Paid Pulse Pro Docker installs use the private Pulse Pro registry rather than
the public `rcourtman/pulse` image. Open <https://pulserelay.pro/download.html>,
enter your activation key in the page and use its registry login instructions
on the host that already runs Pulse. Persist the private image for both pull
and recreation as described in [server updates](#-updates); an image override
used for only the pull does not select it for the later recreation.

### Disabling Update Features

Pulse provides granular control over update features via environment variables on the **Pulse server**:

| Variable | Description |
|----------|-------------|
| `PULSE_DISABLE_DOCKER_UPDATE_ACTIONS` | Disables image-update actions while still detecting updates. Start/stop/restart have separate controls. |

**Example - Disable image updates** (continue detecting updates):
```yaml
services:
  pulse:
    image: ${PULSE_IMAGE:-rcourtman/pulse:v6.12.0}
    environment:
      - PULSE_DISABLE_DOCKER_UPDATE_ACTIONS=true
```

This setting is not a monitoring-only security boundary: it does not disable
container lifecycle actions or revoke agent command permissions. For
monitoring-only installs, leave command execution disabled on the agent and do
not grant command execution permission to monitoring tokens. See
[container lifecycle requirements](#️-container-lifecycle-actions).

To disable registry checks entirely, set `PULSE_DISABLE_DOCKER_UPDATE_CHECKS=true` on the **agent**.

You can also toggle **Hide update buttons** from the UI in **Settings → System → General** under **Docker / Podman updates**.

---

## Reviewed Compose service updates

Open **Docker → Applications**, select the project on its runtime, then use
**Update** on a service container. The review names the project, service,
deployment owner, current image and proposed immutable digest. An administrator
approves the change through Pulse's normal action review. Monitoring and
service checks work with command access turned off.

To enable source updates, install the command-enabled agent directly on the
Docker host. Set `PULSE_DOCKER_COMPOSE_SOURCES` (or
`--docker-compose-sources`) to the absolute path of an operator-owned JSON file
and restart the agent. For example:

```json
{
  "projects": [
    {"project": "photos", "mode": "local", "file": "/srv/photos/compose.yaml"},
    {
      "project": "catalog",
      "mode": "git",
      "repository": "/srv/deployments",
      "remote": "origin",
      "branch": "main",
      "file": "apps/catalog/compose.yaml"
    }
  ]
}
```

Give the registry, source directory, repository configuration and deployment
environment the same access protections as the agent account. The agent uses
container labels to identify a service. The registration supplies the only
file or Git destination it can change. A service needs a literal registry
image in the registered file. Builds, merged or extended definitions, and
multi-file deployments stay with their deployment owner.

- **Local Compose** requires Linux, a local Docker socket, Docker Compose v2
  or later, and a single running service container. Deploy the original
  service with the registered file and its parent as the project directory.
  Pulse checks the deployed configuration hash, pulls the approved image,
  changes that service's image, and invokes Compose for that service with
  dependencies and builds disabled. Source review expires if the service,
  file or current image changes.
- **Git** requires a local checkout, a current remote-tracking branch, a
  configured commit identity and permission to push a new review branch.
  Pulse publishes `pulse/service-update/<action-id>` and records the branch
  and commit in the action result. Review and merge it using your normal
  Git workflow. Your deployment controller performs the rollout.
- **Verify** under **Service deployments → Refresh observations**. Pulse
  compares the running service's image inventory with the reviewed manifest
  and shows the result of fresh linked HTTP checks. A published proposal, a
  running replacement and a successful endpoint check are separate events.
  If no HTTP check is attached, add one under **Service checks**. Reading
  **Service deployments** history requires administrator privileges or
  action-approval access. Sessions without it skip deployment-history requests
  and see `"Service deployment history requires administrator privileges or
  action approval access."`.
- **Recover** a local deployment by inspecting the registered file and its
  adjacent `.pulse-before-<action-id>` copy. Review subsequent edits before
  restoring the previous image and redeploying the service. After an
  interrupted agent run, inspect the source, service and any
  `.pulse-update-lock` directory before clearing a stale lock. For Git, close
  an unmerged proposal or revert the merged change through the deployment
  controller. Restore application data from its own backup when the update
  changed stored data.

## ▶️ Container Lifecycle Actions

Pulse can start, stop, and restart Docker / Podman containers directly from the UI. Running containers offer **stop** and **restart**. Stopped containers offer **start**. A container stuck in a restart loop offers **stop**, which ends the loop.

### Requirements

- **Pulse Agent** installed on the container host (see [Unified Agent](UNIFIED_AGENT.md)) and currently connected
- **Command execution enabled** on the agent — it is disabled by default. Either:
  - start the agent with `--enable-commands` (or `PULSE_ENABLE_COMMANDS=true`), or
  - tick **Allow Pulse to run commands on this host** in the token step of **Settings → Infrastructure** before copying the install command, which adds the flag and grants the token the command execution permission. Pulse can then run commands as root on that host: this is the full-trust combined profile, not a least-privilege setting
  - an agent installed without it cannot be switched on from Pulse; run the new install command on the host. On the host's **Manage** dialog in **Settings → Infrastructure**, **Remote commands** opens the installer with this option already ticked
- **Admin approval**: every lifecycle action requires confirmation by an admin in the UI before it runs. The agent then verifies the container's state before the change and confirms it actually reached the requested state afterwards.

### Limitations

- If the Docker daemon has **authorization plugins** configured, Pulse blocks all daemon-mutating commands on that host (see advisory GO-2026-4887) and the lifecycle buttons are not offered. Podman hosts are not affected.
- Actions are unavailable while the host's Docker inventory is stale or the agent is disconnected.
- In read-only or demo sessions, container start, stop, and restart controls are hidden in the resource detail drawer and replaced with `—` (`"Container actions are disabled in read-only mode"`) in the Docker table.

---

## 🛠️ Troubleshooting

- **Forgot Password?**
  Follow the [password recovery guide](TROUBLESHOOTING.md#i-forgot-my-password).
  Update the active credential source; do not delete `.env`, remove the data
  volume or repeat setup. A deployment-supplied password overrides the generated
  file, and changing Docker's managed environment needs a recreate/redeploy,
  not just a restart. SSO accounts and temporary lockouts have separate paths.

- **Logs**
  Use the [bounded Docker log reader](TROUBLESHOOTING.md#inspect-notification-logs)
  on the host running the Pulse server, with its actual container name. It reads
  both output streams with a deadline, time window and record limit; a failed
  read is not an empty log. Review the excerpt privately and share only the
  relevant redacted error, not credentials, private host details or the full log.
  Do not follow logs indefinitely or repeat a failed update to collect evidence.

- **Shell Access**
  ```bash
  docker exec -it pulse /bin/sh
  ```

## Check the running Pro image

A successful pull or a matching version does not tell you which build is
running. On the same Docker host and in the same context as your existing Pulse
deployment, use its regular server container, not a stopped or temporary one.
Replace `pulse` with its actual container name and set `expected` to the complete
`repository@sha256:…` reference you selected in Private Downloads for that
update. This is an image reference, not an activation key. Run the check in
Bash. It does not pull, recreate or restart anything.

```bash
(
  container='pulse'
  expected='paste-the-selected-image-reference-here'
  unconfirmed() { printf 'Running image unconfirmed: %s\n' "$1" >&2; exit 1; }

  [[ "$expected" =~ ^[^[:space:]@]+@sha256:[0-9a-f]{64}$ ]] ||
    unconfirmed 'use the complete repository@sha256 reference'
  snapshot() {
    docker container inspect --format \
      '{{.Id}} {{.Image}} {{.State.Status}} {{.State.StartedAt}}' -- "$container"
  }
  before=$(snapshot) || unconfirmed 'cannot inspect the container'
  read -r id image status started <<< "$before"
  [[ "$status" == running && "$id" =~ ^[0-9a-f]{64}$ &&
     "$image" =~ ^sha256:[0-9a-f]{64}$ ]] || unconfirmed 'need a running container'
  timestamp='^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]{1,9})?(Z|[+-][0-9]{2}:[0-9]{2})$'
  [[ "$started" =~ $timestamp &&
     "$started" != 0001-* ]] || unconfirmed 'Docker did not report a start time'
  refs=$(docker image inspect --format '{{range .RepoDigests}}{{println .}}{{end}}' \
    -- "$image") || unconfirmed 'cannot read registry references for the running image'
  grep -Fqx -- "$expected" <<< "$refs" || unconfirmed 'the selected reference is not recorded'
  version=$(docker container exec -- "$id" /app/pulse --version) ||
    unconfirmed 'cannot read the running version'
  [[ -n "$version" ]] || unconfirmed 'the container did not report a version'
  after=$(snapshot) || unconfirmed 'cannot recheck the container'
  [[ "$before" == "$after" ]] || unconfirmed 'the container changed or restarted during the check'
  printf 'Selected private image matches the running container.\n%s\n' "$version"
)
```

A local image ID is not a registry digest. The check matches the entire
repository reference and compares the container's start time before and after
reading its version. Docker can keep the same container ID across a restart.

Look for the image match **and** `Pulse Pro` with the version you chose.
Then check service health and that monitoring has resumed. A match does not
prove the licence activated. If the result is unconfirmed, leave the working
installation alone. Do not pull again, recreate or change the licence just to
check. If a restart was already under way, wait for the service to settle
before checking again.
