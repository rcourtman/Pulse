# Pulse upgrade notes

## Highlights

- APT checks now require permission on each machine. See **Settings > Infrastructure** for agent status and instructions.

## Breaking changes

Earlier Linux agents checked for pending APT updates automatically. **Upgrading the agent turns these checks off by default.** Other monitoring continues. A missing package count means the current count is unknown.

## Upgrade notes

Open **Settings > Infrastructure > Package update checks (APT)** to review each agent. To resume reporting, set `PULSE_ENABLE_APT_UPDATE_CHECKS=true` in the agent's service environment on that machine and restart the agent. Set it to `false` and restart to stop checks.

The check is optional because the agent runs a local APT simulation and sends package names and versions to Pulse and any configured observers. It does not install updates. Remote commands can stay off. See [the agent guide](../UNIFIED_AGENT.md) for systemd instructions and the data included in each report.
