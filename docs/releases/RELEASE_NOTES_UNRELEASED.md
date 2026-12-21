# Pulse upgrade notes

## Highlights

- Package update checks are optional. You choose which Linux machines report available updates. Checks never install packages.

## Breaking changes

Earlier Linux agents checked for pending APT updates automatically. **Upgrading the agent turns these checks off by default.** Other monitoring continues. A missing package count means the current count is unknown.

## Upgrade notes

Open **Settings > Infrastructure > Package update checks (APT)** to review each agent. To resume reporting, set `PULSE_ENABLE_APT_UPDATE_CHECKS=true` in the agent's service environment on that machine and restart the agent. Set it to `false` and restart to stop checks.

The agent uses local package lists, sends results to Pulse and any configured observers, and does not install updates. Remote commands can stay off. See [the agent guide](../UNIFIED_AGENT.md) for systemd instructions and the data included in each report.
