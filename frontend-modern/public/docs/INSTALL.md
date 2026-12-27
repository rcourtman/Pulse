# 📦 Installation Guide

Pick one, then [get the setup token and create your account](#-first-time-setup):

| You have | Use |
|---|---|
| Docker | [`docker run`](#docker) or [Docker Compose](#docker-compose) |
| Proxmox VE | [The LXC installer](#proxmox-ve-lxc-installer), run on the Proxmox host |
| A Linux server with systemd | [The Linux installer](#2-bare-metal--systemd) |
| Kubernetes | [The Helm chart](#1-kubernetes-helm) |

You can [check a download's build provenance](#verify-release-build-provenance) first.

> **Paid Pulse Pro / Relay / legacy customers:** GitHub release assets and the
> public `rcourtman/pulse` Docker image are Community builds. They can accept an
> activation key, but they do not include the private Pulse Pro runtime hooks.
> Use <https://pulserelay.pro/download.html> with your activation key to get the
> private Pulse Pro Docker image or Linux archive. For Docker Compose, use the
> `PULSE_IMAGE`-aware image line shown below, or replace a hardcoded
> `rcourtman/pulse` image line with the private image shown on the download
> page.

## System Requirements

Pulse runs as a single Go binary with built-in SQLite history and no external database stack.

| Resource | Recommended baseline | Notes |
|---|---|---|
| **CPU** | 1-2 vCPU | `amd64` and `arm64` (plus `armv7`, `armv6`, and `386` Linux archives), suitable for standard x86 hosts, mini PCs, and Raspberry Pi 4/5 class boards |
| **Memory** | 1 GiB RAM | Fresh idle server uses ~55 MiB RSS and boots in a 512 MiB container. A typical multi-node homelab runs around 200-250 MiB RSS, leaving headroom for spikes and updates |
| **Disk** | 4 GiB | The `pulse` binary is ~63 MiB, and the Community release archive for one platform is ~65 MiB compressed / ~160 MiB unpacked. Pulse Pro archives also bundle the agents for every platform (~300 MiB / ~800 MiB). Keep at least 1.2 GiB free for in-place upgrades and automatic config backups |

For large multi-cluster estates, long metric or audit retention, or heavy AI Patrol usage, allocate more RAM and disk accordingly.

## 🚀 Quick Start (Recommended)

The signed-installer commands below require Bash, curl and OpenSSH's
`ssh-keygen`. A minimal Debian or Ubuntu has neither: install them first with
`apt update && apt install curl openssh-client`. Each download keeps certificate verification enabled, follows
only HTTPS redirects, allows five seconds to connect and sixty seconds in total,
and makes no automatic retry. Keep `--disable` first: a local curl configuration
must not add other URLs, disable TLS verification or change these transfers.
Both downloads and the signature check must succeed before the installer runs.
A verified signature proves authenticity, not successful installation or recovery.
If the installer itself fails or its outcome is uncertain, inspect the existing
service/container using [startup checks](#installation-did-not-reach-a-usable-server)
and the [recovery instructions](RECOVERY.md) before another attempt.

### Proxmox VE (LXC installer)
If you run Proxmox VE, the easiest and most “Pulse-native” deployment is the official installer which creates and configures a lightweight LXC container.

This installs the current stable version. To install another, change
`PULSE_VERSION`. Run this as root in the Proxmox host's own shell, not inside a
container:

```bash
(
set -e
export PULSE_VERSION=v6.11.1
pulse_installer_dir="$(mktemp -d)"
trap 'rm -rf "$pulse_installer_dir"' EXIT
cd "$pulse_installer_dir"
curl --disable --fail --silent --show-error --location \
  --proto '=https' --proto-redir '=https' --connect-timeout 5 --max-time 60 \
  --output install.sh \
  "https://github.com/rcourtman/Pulse/releases/download/${PULSE_VERSION}/install.sh"
curl --disable --fail --silent --show-error --location \
  --proto '=https' --proto-redir '=https' --connect-timeout 5 --max-time 60 \
  --output install.sh.sshsig \
  "https://github.com/rcourtman/Pulse/releases/download/${PULSE_VERSION}/install.sh.sshsig"
ssh-keygen -Y verify \
  -f <(printf '%s\n' 'pulse-installer namespaces="pulse-install" ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIMZd/DaH+BldzOkq1A8KVTcFk73nAyrE8aJOyf7i00jm pulse-installer') \
  -I pulse-installer \
  -n pulse-install \
  -s install.sh.sshsig < install.sh
bash install.sh --version "${PULSE_VERSION}"
)
```

The signed server installer uses that Pulse release, which contains the
Linux server archive; it does not ask for a GitHub personal access token. A
`helm-chart-*` release contains a Kubernetes chart, not that archive. If a
different helper selects a Helm-chart release or asks for a GitHub token, stop
instead of supplying one or blindly retrying. On the Proxmox host, check
`pct list` for a partly created Pulse container first; do not run a fresh
installer over an existing container without checking its state.

> **Note**: The GitHub `install.sh` is the **server** installer. The agent installer is served from your Pulse server at `/install.sh` (see **Settings → Infrastructure → Install on a host**). Do not use the GitHub server installer to install or update `pulse-agent`.

### Docker
Ideal for containerized environments or testing.

```bash
docker run -d \
  --name pulse \
  -p 7655:7655 \
  -v pulse_data:/data \
  -e PULSE_DEPLOYMENT_METHOD=docker_run \
  --restart unless-stopped \
  rcourtman/pulse:v6.11.1
```

Then open `http://<your-ip>:7655` and continue with
[bootstrap-token setup](#step-1-get-the-token) in your browser. Do not add an example password to the command.

### Docker Compose
Create a `docker-compose.yml` file:

```yaml
services:
  pulse:
    image: ${PULSE_IMAGE:-rcourtman/pulse:v6.11.1}
    container_name: pulse
    restart: unless-stopped
    ports:
      - "7655:7655"
    volumes:
      - pulse_data:/data
    environment:
      - PULSE_DEPLOYMENT_METHOD=docker_compose

volumes:
  pulse_data:
```

Start it with `docker compose up -d`, then open `http://<your-ip>:7655`.

The `PULSE_IMAGE` variable lets paid Docker users switch the same compose file
to the private Pulse Pro image shown on
<https://pulserelay.pro/download.html> without rebuilding the file around a
second deployment path.

Leave authentication overrides unset for a new install and complete
[bootstrap-token setup](#step-1-get-the-token) in your browser. Do not deploy a
shared example password. If automation must skip setup, use a private
deployment-managed credential source. The
[authentication guide](CONFIGURATION.md#private-docker-authentication-file)
explains the visibility and override limits; its `docker run --env-file`
example is not a Compose interpolation recipe.

For an existing installation, preserve its image, data mounts and managed
configuration; do not reset authentication to repeat first-time setup. If you
used a shared example password, replace it in your deployment's credential
source. A deployment-supplied password takes precedence over changes made in
Pulse's password-change UI. Hashing it inside Pulse does not remove the
original value from Docker's environment or your deployment file. Never share
full `docker inspect` or resolved Compose output.

> **Note**: Docker monitoring requires the unified agent on the Docker host with socket access; the Pulse server container does not need `/var/run/docker.sock`. See [UNIFIED_AGENT.md](UNIFIED_AGENT.md).

---

## 🛠️ Installation Methods

### 1. Kubernetes (Helm)
Deploy to your cluster using our Helm chart.

```bash
helm repo add pulse https://rcourtman.github.io/Pulse
helm repo update
helm upgrade --install pulse pulse/pulse \
  --namespace pulse \
  --create-namespace
```
See [KUBERNETES.md](KUBERNETES.md) for ingress and persistence configuration.

### 2. Bare Metal / Systemd
For Linux servers (VM or bare metal), use the official installer:

```bash
(
set -e
export PULSE_VERSION=v6.11.1
pulse_installer_dir="$(mktemp -d)"
trap 'rm -rf "$pulse_installer_dir"' EXIT
cd "$pulse_installer_dir"
curl --disable --fail --silent --show-error --location \
  --proto '=https' --proto-redir '=https' --connect-timeout 5 --max-time 60 \
  --output install.sh \
  "https://github.com/rcourtman/Pulse/releases/download/${PULSE_VERSION}/install.sh"
curl --disable --fail --silent --show-error --location \
  --proto '=https' --proto-redir '=https' --connect-timeout 5 --max-time 60 \
  --output install.sh.sshsig \
  "https://github.com/rcourtman/Pulse/releases/download/${PULSE_VERSION}/install.sh.sshsig"
ssh-keygen -Y verify \
  -f <(printf '%s\n' 'pulse-installer namespaces="pulse-install" ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIMZd/DaH+BldzOkq1A8KVTcFk73nAyrE8aJOyf7i00jm pulse-installer') \
  -I pulse-installer \
  -n pulse-install \
  -s install.sh.sshsig < install.sh
sudo bash install.sh --version "${PULSE_VERSION}"
)
```

If you are already root and the system has no `sudo`, leave `sudo` out of the
last command. The installer ends with the address to open and the setup token.

> **Note**: This installs the Pulse server. Use the `/install.sh` endpoint from **Settings → Infrastructure → Install on a host** for installing or upgrading `pulse-agent` on monitored hosts.

<details>
<summary><strong>Manual or custom systemd services (advanced)</strong></summary>

For a **new Pulse server**, use the signed installer above rather than copying
one binary and writing a minimal service unit. The installer creates the
`pulse` service account, prepares the release tree and data ownership, and
installs the server service and update assets together. Its server unit uses
`User=pulse`, `Group=pulse`, `NoNewPrivileges=true`, `PrivateTmp=true`,
`ProtectSystem=strict` and `ProtectHome=true`, with writes limited to the
installation and data directories. Pulse's server does not need a root service;
the separate host **agent** has different privilege requirements (see
[Agent Security](AGENT_SECURITY.md)).

For an **existing manual or custom installation**, first inspect its effective
service settings locally. This read-only command does not print environment
values or credentials:

```bash
systemctl show pulse.service \
  --property=LoadState \
  --property=User \
  --property=Group \
  --property=NoNewPrivileges \
  --property=PrivateTmp \
  --property=ProtectSystem \
  --property=ProtectHome
```

Use your actual server unit name if it differs; older installations may use
`pulse-backend.service`. Interpret these settings only when
`LoadState=loaded`; `LoadState=not-found` means the selected unit is missing,
not that a root service is running. For a loaded service, an empty `User=`
means systemd runs it as root. Missing hardening is not repaired just by
downloading a new binary:
**the installer preserves existing service units during updates**, including
custom units.

Do not overwrite a working unit, change only its service user, or reinstall over
an existing data directory to match these settings. Before a migration, follow
[the recovery guide](RECOVERY.md), preserve the data directory and its encryption
key, and record the active data path and deployment-managed configuration
privately. Check that the intended service account can access that state and
that required integrations work with the chosen sandbox. Do not loosen data
permissions, remove authentication or share a full unit/environment dump as a
shortcut.

</details>

---

## Installation did not reach a usable server

An installer banner, a zero exit status or a verified download is not proof of
a usable Pulse server. Keep the original result and time; do not rerun the
installer, restart the host or repeat first-time setup just to obtain evidence.
Suspect an LXC memory stop?
[Check the Proxmox host's kernel log](TROUBLESHOOTING.md#after-a-memory-cgroup-kill).

For **systemd or Proxmox LXC server installs**, separate these observations:

1. **Container or host state.** A running LXC does not establish that Pulse is
   running inside it. If the LXC is stopped or its state is uncertain, retain
   that fact; do not boot it merely to run the check below. A whole-container
   stop is different from a stopped Pulse service.
2. **Pulse service state.** In the affected server's existing shell or console
   (inside the Pulse LXC, not on its Proxmox host), this bounded read shows only
   selected service-state properties, not environment values or log content:

   ```bash
   timeout -k 1 5 \
     systemctl show \
     pulse.service --no-pager \
     --property=LoadState \
     --property=ActiveState \
     --property=SubState \
     --property=Result
   ```

   Use the actual server unit name recorded by your installation if it differs;
   do not substitute `pulse-agent.service`. `LoadState=not-found` can mean a
   wrong unit name or incomplete service installation. An error, timeout or
   missing property is an **unavailable read**, not evidence of an inactive or
   healthy service. `ActiveState=active` describes this observation only; it
   does not establish application readiness or explain an earlier stop.
3. **Web access.** Open the existing Pulse address in your browser. A reachable
   login/setup page, successful sign-in and current monitoring are separate
   observations; an active service alone does not establish them. Do not remove
   authentication or change firewall/TLS settings merely to make a check pass.

For **Docker, Compose or Kubernetes**, inspect the existing deployment's state
and image reference in its manager instead; the systemd command above is not a
container-health check. Do not recreate containers, remove volumes or change
images just to diagnose startup.

Keep configuration, encryption keys, persistent data and rollback copies intact.
If the service cannot be confirmed running, use the existing
[bounded local log reader](TROUBLESHOOTING.md#inspect-notification-logs) where
safe, then the [state-preserving recovery guidance](RECOVERY.md). Keep full
journals and service/environment dumps private. A report can use the original
error, relevant state properties, attempted version and recovery already
performed; unknowns are valid, and another install attempt is not required.
Continue below only for a genuinely new installation with a reachable setup
page; an existing installation's login belongs to
[login recovery](TROUBLESHOOTING.md#i-forgot-my-password), not new setup.

## 🔐 First-Time Setup

Pulse is secure by default. On first launch, you must retrieve a **Bootstrap Token** to create your admin account.

### Step 1: Get the Token

| Platform | Command |
|----------|---------|
| **Docker** | `docker exec pulse /app/pulse bootstrap-token` |
| **Docker app UIs** (Unraid, Portainer, TrueNAS apps) | Open the Pulse container's console and run `/app/pulse bootstrap-token` |
| **Kubernetes** | `kubectl -n pulse exec deploy/pulse -- /app/pulse bootstrap-token` |
| **Systemd** | `sudo pulse bootstrap-token` |
| **Proxmox LXC** | `pct exec <ctid> -- /usr/local/bin/pulse bootstrap-token` (run on the Proxmox host; the installer prints this command with your container ID at the end of the install) |

The Proxmox path must be absolute. `pct exec` runs with `PATH=/sbin:/bin:/usr/sbin:/usr/bin`, which does not include `/usr/local/bin`, so a bare `pulse` fails with `No such file or directory`.

> **Important**: Paste the token string printed by the command above. Do not paste the raw `.bootstrap_token` file contents directly. In v6 that file may contain an encrypted JSON snapshot rather than the usable setup token.

If the command prints `NO BOOTSTRAP TOKEN FOUND`, Pulse has no setup token to
show. Either setup is already complete, authentication is configured through the
environment, or the server has not started yet. Open Pulse in your browser: a
sign-in page means setup is complete, so sign in instead. If the page does not
load, check that [the server started](#installation-did-not-reach-a-usable-server).

### Step 2: Create Admin Account
1. Open `http://<your-ip>:7655`. For a Proxmox LXC install, use the container's
   address, not the Proxmox host's. The Helm chart's service is reachable only
   inside the cluster by default. Until you configure an ingress, run
   `kubectl -n pulse port-forward svc/pulse 7655:7655`, leave it running, and
   open `http://localhost:7655` on the same computer.
2. Paste the **Bootstrap Token** and select **Verify bootstrap token**.
3. Under **Create your admin account**, choose a username and either
   **Auto-generate** a password or enter a **Custom password** of at least 12
   characters. Review the **Usage statistics** setting, then select
   **Create Account & Continue**.
4. Save the username, password and **Admin API Token** shown under
   **Credentials you must save now**, or select **Download credentials**. Pulse
   shows them only once. The token has full administrator access, so do not use
   it for agents.
5. Select **Add infrastructure** and connect your first system. You can return
   to this later from **Settings → Infrastructure**.
6. Open **Alerts**. A new install holds notifications until you start delivery.
   While the **Notifications are paused** card is shown, no alert reaches you.
   Set up a destination, then select **Turn on delivery**.
7. Open **Settings → Infrastructure → Install on a host** and install the
   unified agent only on hosts where you need agent-provided telemetry. For
   Proxmox, start with API-only monitoring when inventory, node status,
   VM/container status, and storage metrics are enough; use agents for
   inside-guest Docker/Podman visibility, host SMART/temperature data, local
   ZFS/Ceph/mdadm detail, or other telemetry that requires local host access.
   See [Agent Security](AGENT_SECURITY.md).

**API-only does not mean guest-agent-free.** VM filesystem and memory requests
through QEMU Guest Agent can share the channel used by freeze-enabled backups.
Read-only permissions do not prove backup safety. Do not add permissions,
enable or restart an agent, or send manual guest-agent probes during a backup,
freeze or thaw. Use the existing
[backup safety precaution](VM_DISK_MONITORING.md#backup-safety). Stopping Pulse
also stops its monitoring and alerts. An OK backup task does not prove
successful thaw.

> **Note**: If you configure authentication via environment variables (`PULSE_AUTH_USER`/`PULSE_AUTH_PASS`), the bootstrap token is automatically removed and this step is skipped.

### Set up with your own AI

If you use an AI assistant that can run commands on your home network, such as
Claude Code, Codex or OpenCode, it can set Pulse up for you. An ordinary chat
website can't, because it can't reach your Pulse. Whatever the assistant reads,
including the names of your systems, goes to the company that runs it, unless
the model runs at home.

1. Create your admin account in the browser, as described above.
2. Make a setup key. It stops working after 24 hours. `curl` asks for your
   Pulse password:

   ```bash
   curl -u admin -X POST http://YOUR-PULSE-ADDRESS:7655/api/security/tokens \
     -H 'Content-Type: application/json' \
     -d '{"name":"AI setup","scopes":["setup:assist"],"expiresIn":"24h"}'
   ```

3. Put your address and the `token` from the reply into this prompt, and give it
   to your assistant:

```text
Set up my Pulse monitoring server for my home.

Pulse is at http://YOUR-PULSE-ADDRESS:7655
Send this key as the X-API-Token header: YOUR-SETUP-KEY
It works for 24 hours. It can read what Pulse sees, connect systems, add checks and webhooks, and change alert levels. It can't change or remove existing connections, read saved passwords or update Pulse. If Pulse refuses something, tell me and I'll do it.
The guide to Pulse's API is at http://YOUR-PULSE-ADDRESS:7655/docs/API.md. Alert settings are explained in http://YOUR-PULSE-ADDRESS:7655/docs/ALERTING.md.

1. Look first. Read what Pulse already has. Then ask me what I run, where I want alerts sent, and what is switched off or left out of backups on purpose. Don't scan my network without asking.
2. Save a copy of the current alert settings (GET /api/alerts/config) in a file, so that they can be put back.
3. Show me every change you plan, in plain words, and wait for my yes.
4. Ask me again before you run a command on any of my machines, install or restart anything, or send anything to a new place.
5. Connect each system with its own account that can only read what Pulse needs. Check its certificate with me. Keep passwords and keys out of the chat and out of commands: ask me to put them in a file only I can read.
6. Set alert levels from real readings. To change a group of alert levels, read the whole group, change it and send all of it back. Then read it again to check that nothing else changed. When you add a private network for webhooks, keep the ones already there.
7. If something is off or not backed up on purpose, leave it that way and turn off its alert instead.
8. Before you turn alerts on, or turn on a new kind of alert, tell me how many would be sent straight away. Then send one test and ask me if it arrived.
9. Leave off anything that costs money, uses an AI service, runs commands on my machines or lets Pulse change things by itself. List those for me to decide.
10. Finish by checking that every system is reporting. Tell me what you changed, how to undo it, what you left off, and what needs my attention. Then remind me to cancel this key in Pulse.
```

The key can connect systems and add checks and webhooks, but can't change or
remove connections you already have, and can't read saved passwords. See
[setup keys](API.md#setup-keys). To cancel it early, revoke **AI setup** in
**Settings → Security → API Access**.

### Scripted setup (no browser)

The same setup runs through the API, for a provisioning script or an AI agent
working over SSH. Run this as root on the Docker host once the `pulse`
container is up. It needs `curl`, `jq` and `openssl`.

```bash
PULSE=http://localhost:7655
SETUP_TOKEN=$(docker exec pulse /app/pulse bootstrap-token | grep -oE '[0-9a-f]{40,}' | head -1)
ADMIN_PASSWORD=$(openssl rand -hex 16)
API_TOKEN=$(openssl rand -hex 24)

# 1. Create the admin account. apiToken is the secret itself and becomes a
#    full-access API token, so generate it; do not pick a short one.
curl -fsS -X POST "$PULSE/api/security/quick-setup" \
  -H "X-Setup-Token: $SETUP_TOKEN" -H 'Content-Type: application/json' \
  -d "{\"username\":\"admin\",\"password\":\"$ADMIN_PASSWORD\",\"apiToken\":\"$API_TOKEN\"}"

# 2. Mint a token for this host's agent and install the agent. It reports the
#    host and every Docker container, including ones started later.
umask 077
curl -fsS -X POST "$PULSE/api/agent-install-command" \
  -H "X-API-Token: $API_TOKEN" -H 'Content-Type: application/json' \
  -d '{"type":"host","name":"docker-host"}' | jq -r .token > /root/pulse-agent-token
curl -fsS "$PULSE/install.sh" -o /root/pulse-agent-install.sh
bash /root/pulse-agent-install.sh --url "$PULSE" --token-file /root/pulse-agent-token --enable-docker

# 3. Start alert delivery. A new install holds notifications until you activate them.
curl -fsS -X POST "$PULSE/api/alerts/activate" -H "X-API-Token: $API_TOKEN"
```

Store `ADMIN_PASSWORD` and `API_TOKEN` in your secret manager. Add a
notification destination with `POST /api/notifications/webhooks`
([Webhooks](WEBHOOKS.md)). A destination on a private address, such as Gotify
or ntfy on your LAN, must first be allowed with
[`webhookAllowedPrivateCIDRs`](CONFIGURATION.md).

---

## 🔄 Updates

The Pulse server and installed Pulse Agents have independent update paths.

### Pulse server updates

#### Automatic Updates (Systemd/LXC only)
Pulse can update the server runtime to the latest stable version.

**Enable via UI**: Settings → System → Updates

#### Manual Update

An update briefly interrupts monitoring and alert delivery. Before changing the
server, record its running version and edition, save the existing deployment
definition privately, and keep a consistent [full-state backup](MIGRATION.md#full-state-recovery)
of every effective data path with its matching keys. A configuration export or
an updater snapshot alone is not a complete data backup. See
[update preparation and recovery limits](DEPLOYMENT_MODELS.md#updates-by-model).

| Platform | Procedure |
|----------|---------|
| **Docker / Compose** | Follow [Docker server updates](DOCKER.md#-updates) from the original deployment, selecting the exact image and updating only the Pulse service. |
| **Kubernetes** | Follow [Helm update precautions](DEPLOYMENT_MODELS.md#kubernetes-helm) for the existing release, namespace, saved values and PVC; retain the chosen chart version and image edition. |
| **Systemd / Proxmox LXC** | **Community:** `sudo /bin/update` (Pulse-owned helper only). **Pro:** follow the matching signed Linux archive instructions at [Pulse Pro downloads](https://pulserelay.pro/download.html). |

For an exact Community target, use `/bin/update --version vX.Y.Z` only when the
Pulse server installer installed that helper. On Proxmox community-scripts
containers, `/bin/update` can belong to a different updater that ignores
`--version`. If the helper is absent or its owner is unknown, do not run it.
A Community server can use the [signed server-installer flow](#2-bare-metal--systemd)
with `PULSE_VERSION` set to the exact target tag. Confirm the existing service
and data/config paths first. Do not apply its default paths over a custom
deployment or replace a private Pro runtime with a public build. Work inside the
existing Pulse LXC, not on the Proxmox host. The same ownership check applies to rollback. After
the service restarts, verify the installed version with `GET /api/version`.

If a helper selects `helm-chart-*` instead of a Pulse server release, follow
[Helm-chart selection checks](AUTO_UPDATE.md#a-helper-selects-a-helm-chart-release)
before another attempt. A chart is not a server archive, and adding
`--version` to an unknown or download-failing helper does not prove an exact
update. Do not recreate the LXC, provide a GitHub token or bypass signatures
to clear that failure.

For Docker without Compose, `docker restart` keeps the old image running.
Select the target in the existing saved deployment and pull it successfully
before stopping the current container. Recreate through that deployment with
the same data mount, ports, credentials and other settings, not a fresh example
command. If data is stored only in the container's writable layer, or an
anonymous volume could be removed by `--rm`, stop here until it has a consistent
backup and a checked persistent-data recovery path. Do not delete or prune
volumes, or start a second Pulse against the same writable data.

After rollout, check the running image, Pulse server version, service health
and ordinary monitoring and alert delivery. If the update fails or its result
is uncertain, check the current state before retrying; follow
[Rollback](#rollback) without assuming that reverting an image restores data.

Public GitHub server archives and `rcourtman/pulse` are Community builds, even
with a matching version and valid signature. Keep your current Pro runtime
until the matching private image or signed Linux archive is available from
[Pulse Pro downloads](https://pulserelay.pro/download.html). A public build
removes the private runtime hooks.

### Pulse Agent updates

Eligible agents check the Pulse server for updates and apply them
asynchronously. A current server version therefore does not prove every agent is
current. PVE host agents, legacy agents, agents with auto-update disabled, and
agents whose authentication, connection state, download, trust, or self-test
checks fail require manual handling.

Open an outdated-agent notice, or use **Agent Doctor** at
`/settings/infrastructure/agent-doctor`, to review the agents Pulse currently
sees and copy the platform-specific command for each host. This surface provides
commands for the operator to run on the host; it does not remotely execute the
update. Use **Settings → Infrastructure → Install on a host** for a first install
or an in-place agent reinstall.

### Rollback
An update error does not establish which version is running. Check the running
version and service health before retrying or rolling back, and preserve the
failed installation and update logs.

In-app update snapshots and updater-script backups have different contents and
lifetimes. Neither is guaranteed to include all active data; an older binary
also may not understand data migrated by a newer version. Update History is
not a full-state recovery tool, and a recorded backup path is not proof of a
complete backup.

Check the [version-specific snapshot scope](AUTO_UPDATE.md#what-an-update-snapshot-contains)
and the separate [installer configuration snapshots](AUTO_UPDATE.md#installer-configuration-snapshots).
Use the [stopped-service recovery procedure](AUTO_UPDATE.md#manual-rollback)
when data needs restoring. Keep matching data and keys together, verify the
backup privately and preserve reversible copies of the failed state. Do not
replace live runtime data or delete it to make a rollback fit.

---

## Windows code-signing status

Pulse was accepted into the SignPath Foundation open-source programme on
2026-08-06, and SignPath Foundation issued the production release certificate
on 2026-12-08. Stable releases from `v6.11.0` onward Authenticode-sign the
Windows Unified Agent community binaries (`pulse-agent-windows-amd64.exe`,
`pulse-agent-windows-arm64.exe`, and `pulse-agent-windows-386.exe`) through
SignPath Foundation. Prerelease builds (`alpha`, `beta`, and `rc`) and
historical releases prior to `v6.11.0` are not Authenticode-signed and may show
an Unknown Publisher warning. Published checksums and detached Pulse signatures
remain mandatory on every release. Test-signed artifacts use an untrusted
certificate and are never published as production releases.

See the [Code Signing Policy](CODE_SIGNING_POLICY.md) for build provenance,
approval roles, signing scope, and reporting requirements. Release downloads
are published on the [GitHub Releases page](https://github.com/rcourtman/Pulse/releases).

## Verify release build provenance

New release packets include `release-build-provenance.sigstore.json`, the
Sigstore bundle emitted by the hosted workflow that assembled and validated
the candidate. Verify a downloaded asset against that exact workflow and the
release source commit with GitHub CLI 2.97.0 or newer:

```bash
export PULSE_VERSION=vX.Y.Z
export PULSE_ASSET=pulse-vX.Y.Z-linux-amd64.tar.gz
gh release download "${PULSE_VERSION}" --repo rcourtman/Pulse \
  --pattern "${PULSE_ASSET}" \
  --pattern release-build-provenance.sigstore.json
SOURCE_SHA="$(gh api "repos/rcourtman/Pulse/releases/tags/${PULSE_VERSION}" \
  --jq .target_commitish)"
printf '%s\n' "${SOURCE_SHA}" > release-source-sha.txt
gh attestation verify "${PULSE_ASSET}" \
  --repo rcourtman/Pulse \
  --bundle release-build-provenance.sigstore.json \
  --signer-workflow github.com/rcourtman/Pulse/.github/workflows/build-release-candidate.yml \
  --source-digest "${SOURCE_SHA}" \
  --deny-self-hosted-runners \
  --predicate-type https://slsa.dev/provenance/v1
```

For an offline target, also run `gh attestation trusted-root >
trusted_root.jsonl` on the connected trusted machine and transfer that file
with the asset, bundle, and `release-source-sha.txt`. On the offline target,
restore `SOURCE_SHA="$(cat release-source-sha.txt)"` and add
`--custom-trusted-root trusted_root.jsonl` to the verification command. Refresh
the trusted root whenever importing newly signed material. An old copy cannot
report later key revocation or rotation.

---

## 🗑️ Uninstall

Removing or stopping the Pulse server also stops monitoring and alert delivery.
This is not an update, rollback or password-reset procedure. Keep persistent
data by default; deleting it erases configuration, history, credentials and
the keys needed to decrypt that installation's data.

Before removing anything, identify the actual service, container or Helm
release and **every effective data path** privately. Keep a consistent,
private [full-state backup](MIGRATION.md#full-state-recovery), including the
matching encryption key and deployment configuration. A configuration export
alone is not a full backup. Let any in-progress Pulse update finish before
removing its installation. Do not post backups, environment files or full
container inspections in an issue.

### Docker and Compose: retain the data mount

The commands below assume `/data` is on a persistent named volume or bind
mount, as in this guide's examples. **Do not use them for state stored only in
the container's writable layer or temporary storage until it has a consistent
backup.** A container created with `--rm` can also delete anonymous volumes
when stopped. Container removal is not a backup.

For the `docker run` example, stop the container normally before removing it:

```bash
docker stop pulse
docker rm pulse
```

For Compose, run this from the **existing** project, using its actual Pulse
service name:

```bash
docker compose stop pulse
docker compose rm pulse
```

These commands do not request volume deletion. Keep the named volume or bind
directory, original image/runtime and deployment settings; a reinstall must
reattach the **same** data mount. Compose normally prefixes volume names with
its project name, so creating a new project or an empty `pulse_data` volume
can look like data loss. Do not add `-v`/`--volumes`, remove the volume or run
volume pruning as part of a data-preserving removal.

### Kubernetes: check claim ownership before uninstalling

Do not assume `helm uninstall pulse -n pulse` retains data. The default Pulse
chart creates a PersistentVolumeClaim without a keep policy; Helm removal can
delete that claim, and the storage reclaim policy can delete its backing data.
`persistence.existingClaim` refers to a separately managed claim, whose
lifecycle must be checked separately. With `persistence.enabled=false`, the
chart uses temporary `emptyDir` storage, lost when the pod is removed.

After verifying persistent storage and its backup, you can stop the default
deployment without uninstalling the chart:

```bash
kubectl scale deployment pulse \
  --namespace pulse \
  --replicas=0
```

Use the actual deployment and namespace. Record the previous replica count
and suspend any controller that would recreate pods. Before permanently
uninstalling, verify the live claim's ownership, retention and reclaim policy
and test recovery from the private backup; do not delete a PVC or namespace
as a troubleshooting step.

### Systemd / Proxmox LXC: disable without erasing data

Identify the active service and any updater first; legacy installs can use
`pulse-backend`, and custom installs can have other names. In an LXC, run
these steps **inside the Pulse container**, not on the Proxmox host.

For the default signed installation, disable its update timer **if present**:

```bash
sudo systemctl disable --now \
  pulse-update.timer
```

Then stop and disable the server:

```bash
sudo systemctl disable --now \
  pulse.service
```

Disable other deployment-managed updaters through their owner too. These
commands leave the binary, service account, units and data in place; they
disable Pulse, not fully uninstall it. Keep `/etc/pulse` (or the actual custom
data directory), its keys and authentication sources together. Do not remove
the service account while retained files still need its ownership.

**Complete removal is a separate, destructive choice.** The signed server
installer's `--uninstall` deletes its configuration/data directory without a
keep-data prompt. It asks for confirmation on a terminal and runs without asking
when there is none. Use it only after
checking the effective install/config paths and a tested private backup, when
you intend that erasure. Do not delete `/bin/update` unless you have verified
it belongs to Pulse; community-scripts containers can use a different helper.

Removing the server does not remove agents on monitored hosts. Use each
agent's [uninstall procedure](UNIFIED_AGENT.md#uninstall), or
[stop an orphaned agent](TROUBLESHOOTING.md#removed-pulse-server-but-pulse-agent-still-logs-connection-failures),
so it does not keep retrying the absent server.
