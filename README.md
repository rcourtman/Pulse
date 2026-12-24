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
[Pulse Patrol](docs/AI.md) checks everything Pulse monitors every few minutes and lists what needs you. It can do more with your own AI provider or a local model. [`pulse-mcp`](cmd/pulse-mcp/README.md#quick-start) lets Claude Code, Codex, or OpenCode [ask what changed overnight](docs/WHAT_HAPPENED_OVERNIGHT.md).

![Pulse Patrol attention inbox](docs/images/pulse-patrol.webp)

</details>

## Install

Single container or Linux service on port `7655` (swap the tag if a [newer release](https://github.com/rcourtman/Pulse/releases/latest) is out). Runs as one Go binary with built-in SQLite history (no external database): recommended baseline is 1-2 vCPU, 1 GiB RAM, and 4 GiB disk (~55 MiB idle RAM, ~200-250 MiB on a typical homelab, `amd64`/`arm64`, see [system requirements](docs/INSTALL.md#system-requirements)).

### Docker

```bash
docker run -d \
  --name pulse \
  -p 7655:7655 \
  -v pulse_data:/data \
  -e PULSE_DEPLOYMENT_METHOD=docker_run \
  --restart unless-stopped \
  rcourtman/pulse:v6.11.0
```

<details>
<summary>Docker Compose</summary>

```yaml
services:
  pulse:
    image: rcourtman/pulse:v6.11.0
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

Signed installer: downloads, verifies against the pinned `pulse-installer` key, then runs:

```bash
export PULSE_VERSION=v6.11.0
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

Open `http://<your-ip>:7655`, paste the one-time token from `docker exec pulse /app/pulse bootstrap-token` (Docker) or `sudo pulse bootstrap-token` (Linux), create your admin account, and add your first system under **Settings → Infrastructure**.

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

- [GitHub Discussions](https://github.com/rcourtman/Pulse/discussions) · [GitHub Issues](https://github.com/rcourtman/Pulse/issues) (read the [safe reporting guidance](docs/TROUBLESHOOTING.md#-getting-help) first and keep credentials out of public attachments) · [GitHub Sponsors](https://github.com/sponsors/rcourtman) · [Ko-fi](https://ko-fi.com/rcourtman)
- **Home Assistant** (third-party projects, not maintained or supported by Pulse): [add-ons that run Pulse](https://github.com/Kosztyk/homeassistant-addons) · [pulse-ha](https://github.com/voznik/pulse-ha), an integration that shows hosts running the Pulse agent, Docker containers and active alerts in Home Assistant. Give an integration its own [API token](docs/API.md#api-token-recommended) with only the `monitoring:read` scope.

## Development & license

Go 1.26 + SolidJS/TypeScript (`npm ci && npm --prefix frontend-modern ci && npm run dev`, proxies `:5173` → `:7655`). See [CONTRIBUTING.md](CONTRIBUTING.md) before opening changes (Pulse works issue-first).

Everything in this repository is [MIT licensed](LICENSE), with no dual licensing and no source-available code. Pulse Pro is a separate commercial product at [pulserelay.pro](https://pulserelay.pro) ([Terms of Service](TERMS.md)).
