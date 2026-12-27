# Pulse

<div align="center">
  <img src="docs/images/pulse-logo.svg" alt="Pulse logo" width="112" />
  <p><strong>Real-time Proxmox, Docker and Kubernetes monitoring that finds what needs attention.</strong></p>

  [![GitHub Stars](https://img.shields.io/github/stars/rcourtman/Pulse?style=flat&logo=github)](https://github.com/rcourtman/Pulse)
  [![GitHub Release](https://img.shields.io/github/v/release/rcourtman/Pulse)](https://github.com/rcourtman/Pulse/releases/latest)
  [![Docker Pulls](https://img.shields.io/docker/pulls/rcourtman/pulse)](https://hub.docker.com/r/rcourtman/pulse)
  [![License](https://img.shields.io/github/license/rcourtman/Pulse)](LICENSE)

  [Live demo](https://demo.pulserelay.pro) · [Documentation](docs/README.md) · [Releases](https://github.com/rcourtman/Pulse/releases) · [Discussions](https://github.com/rcourtman/Pulse/discussions)
</div>

Pulse is a self-hosted monitoring and alerting dashboard for Proxmox, Docker,
Kubernetes, TrueNAS, and Linux/Windows/macOS hosts. One lightweight
server tracks health, backups, availability checks, and metric history, and
alerts you when something needs attention.

![Pulse Proxmox overview](docs/images/pulse-workspace.webp)

<p align="center">
  Try the <a href="https://demo.pulserelay.pro">live demo</a> (Proxmox, <a href="https://demo.pulserelay.pro/docker/overview">Docker</a>, Kubernetes, Alerts). No sign-up required.
</p>

## Who makes Pulse

<img src="docs/images/richard-courtman.webp" alt="Richard Courtman, who makes Pulse" width="120" align="right" />

I'm Richard Courtman. I started Pulse in early 2025 because I kept logging into the Proxmox web UI just to check resource usage. I run it on my own home lab, so I live with every decision I make about it.

I set the direction, decide what reaches you, and answer for everything that ships. If something breaks, it's my problem to fix. Here's [how Pulse is built](docs/AI_TRANSPARENCY.md).

## Inside Pulse

### Built-in metric history
CPU, memory, disk, network I/O, and filesystem charts for every host, guest, and container without external databases.

![Metric history and filesystem diagnostics](docs/images/pulse-history.webp)

### Backup coverage & PBS
Spot unprotected guests, stale backups, and failed sync jobs across Proxmox VE and Proxmox Backup Server.

![Proxmox backup coverage and PBS datastores](docs/images/pulse-backups.webp)

### [Alerts](docs/ALERTING.md) & [Availability](docs/AVAILABILITY.md)
Thresholds plus Ping, TCP, UDP, HTTP(S), and TLS expiry checks via email, Discord, Slack, Telegram, ntfy, Gotify, Pushover, PagerDuty, or webhooks.

![Active alerts and incident triage](docs/images/pulse-alerts.webp)

## Supported platforms

![Zoomed-in views of Docker and Kubernetes monitoring in Pulse](docs/images/pulse-platforms.webp)

| Platform | What Pulse monitors |
|---|---|
| Proxmox VE, PBS & PMG | Nodes, VMs, LXCs, storage, backups, replication, Ceph, mail gateways |
| Docker & Podman | Hosts, containers, Compose projects, Swarm services, image updates |
| Kubernetes | Clusters, nodes, workloads, pods, services, storage, events |
| TrueNAS SCALE & CORE | Pools, datasets, disks, snapshots, replication, apps, VMs |
| Linux, Windows & macOS | Host health, filesystems, networking, temperatures, RAID, availability |

<details>
<summary><strong>More full-screen views: Docker and Podman, Kubernetes, and Pulse Patrol</strong></summary>

### Docker & Podman
Hosts, containers, Compose stacks, Swarm health, and image updates without mounting the Docker socket on Pulse.

![Docker hosts and containers](docs/images/pulse-docker.webp)

### Kubernetes
Multi-cluster health, degraded nodes, pods, deployments, storage, and events in one view.

![Kubernetes clusters and workloads](docs/images/pulse-kubernetes.webp)

### Optional AI & MCP
With your own AI provider or a local model, [Pulse Patrol](docs/AI.md) checks everything Pulse monitors every few minutes and lists what needs you. [`pulse-mcp`](cmd/pulse-mcp/README.md#quick-start) lets Claude Code, Codex, or OpenCode [ask what changed overnight](docs/WHAT_HAPPENED_OVERNIGHT.md). An assistant like that can also [set Pulse up for you](docs/INSTALL.md#set-up-with-your-own-ai), with a key that expires in 24 hours.

![Pulse Patrol attention inbox](docs/images/pulse-patrol.webp)

</details>

## Install

Pulse runs as a single container or Linux service on port `7655`, with built-in SQLite history and no external database. Plan for 1-2 vCPU, 1 GiB RAM and 4 GiB disk. A typical homelab uses 200-250 MiB of RAM ([system requirements](docs/INSTALL.md#system-requirements)). If a [newer release](https://github.com/rcourtman/Pulse/releases/latest) is out, change the version in the commands below.

### Docker

```bash
docker run -d \
  --name pulse \
  -p 7655:7655 \
  -v pulse_data:/data \
  -e PULSE_DEPLOYMENT_METHOD=docker_run \
  --restart unless-stopped \
  rcourtman/pulse:v6.11.1
```

<details>
<summary>Docker Compose</summary>

```yaml
services:
  pulse:
    image: rcourtman/pulse:v6.11.1
    container_name: pulse
    ports:
      - "7655:7655"
    volumes:
      - pulse_data:/data
    environment:
      - PULSE_DEPLOYMENT_METHOD=docker_compose
    restart: unless-stopped
volumes:
  pulse_data:
```

</details>

### Proxmox LXC or Linux

Run this as root, on the Proxmox host to create a new LXC, or on the Linux server itself. You need `curl` and `ssh-keygen` (`apt install curl openssh-client`). The command downloads the installer, checks its signature against the pinned `pulse-installer` key, and runs it only if the check passes:

```bash
export PULSE_VERSION=v6.11.1
curl -fsSLO "https://github.com/rcourtman/Pulse/releases/download/${PULSE_VERSION}/install.sh" &&
curl -fsSLO "https://github.com/rcourtman/Pulse/releases/download/${PULSE_VERSION}/install.sh.sshsig" &&
ssh-keygen -Y verify \
  -f <(printf '%s\n' 'pulse-installer namespaces="pulse-install" ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIMZd/DaH+BldzOkq1A8KVTcFk73nAyrE8aJOyf7i00jm pulse-installer') \
  -I pulse-installer \
  -n pulse-install \
  -s install.sh.sshsig < install.sh &&
bash install.sh --version "${PULSE_VERSION}"
```

Also available: [Kubernetes with Helm](docs/KUBERNETES.md) · [Full install guide](docs/INSTALL.md).

### First run

1. Get the one-time setup token:
   - Docker: `docker exec pulse /app/pulse bootstrap-token`
   - Linux: `sudo pulse bootstrap-token`
   - Proxmox LXC, on the Proxmox host: `pct exec <ctid> -- /usr/local/bin/pulse bootstrap-token`
2. Open `http://<your-ip>:7655` (for an LXC, the container's address) and paste the token.
3. Create your admin account and save the credentials, which Pulse shows only once.
4. Add your first system under **Settings → Infrastructure**.
5. In **Alerts**, set up a destination and select **Turn on delivery**. A new install sends no notifications until you do.

### Do you need an agent?

**Often not.** Proxmox VE, PBS and PMG connect over their API with a read-only token, so no Pulse host agent is required. Install the unified agent from **Settings → Infrastructure → Install on a host** for Docker/Podman, Kubernetes, standalone machines, or SMART/temperature sensors. Command execution stays off by default ([agent security model](docs/AGENT_SECURITY.md)).

> [!NOTE]
> Proxmox VM disk/memory queries use QEMU Guest Agent, which shares the channel used by freeze-enabled backups. Read the [backup safety precaution](docs/VM_DISK_MONITORING.md#backup-safety) before changing guest-agent settings during backups.

## Editions

- **Community (free, MIT):** full self-hosted monitoring (not gated by system or resource count), core SSO, update alerts, and Patrol with your own AI provider or local model.
- **Pro:** Community plus Patrol investigation/fixes, centralized agent profiles, RBAC, audit logging, and reporting ([capability reference](docs/PULSE_PRO.md) · [plans](https://pulserelay.pro)).
- **MSP:** isolated per-client workspaces under one Pulse Account, with a 60-day free trial for two clients at [Pulse for MSPs](https://pulserelay.pro/msp).

> [!IMPORTANT]
> GitHub releases and `rcourtman/pulse` are Community builds. Pro and legacy customers download from the [Pulse download portal](https://pulserelay.pro/download.html). Relay is no longer sold: existing subscribers keep Pro features at their current price, and paired phones keep working until **31 March 2027** ([details](docs/PULSE_PRO.md)).

## Documentation

- **Docs:** [Install](docs/INSTALL.md) · [Configuration](docs/CONFIGURATION.md) · [Production security](docs/PRODUCTION_SECURITY.md) · [API](docs/API.md) · [Troubleshooting](docs/TROUBLESHOOTING.md) · [Architecture](ARCHITECTURE.md) · [Security](SECURITY.md) · [Privacy](docs/PRIVACY.md) · [Code signing](docs/CODE_SIGNING_POLICY.md)
- **Other languages:** [Deutsch](docs/i18n/de/README.md) · [Español](docs/i18n/es/README.md) · [Français](docs/i18n/fr/README.md)

## Community and support

- [GitHub Discussions](https://github.com/rcourtman/Pulse/discussions) · [GitHub Issues](https://github.com/rcourtman/Pulse/issues) (read the [safe reporting guidance](docs/TROUBLESHOOTING.md#-getting-help) first and keep credentials out of public attachments) · [Home Assistant add-ons](https://github.com/Kosztyk/homeassistant-addons) · [GitHub Sponsors](https://github.com/sponsors/rcourtman) · [Ko-fi](https://ko-fi.com/rcourtman)

## Development & license

Go 1.26 + SolidJS/TypeScript (`npm ci && npm --prefix frontend-modern ci && npm run dev`, proxies `:5173` → `:7655`). See [CONTRIBUTING.md](CONTRIBUTING.md) before opening changes (Pulse works issue-first).

Everything in this repository is [MIT licensed](LICENSE), with no dual licensing and no source-available code. Pulse Pro is a separate commercial product at [pulserelay.pro](https://pulserelay.pro) ([Terms of Service](TERMS.md)).
