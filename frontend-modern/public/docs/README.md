# Pulse documentation

Start here for installation, platform setup, security, operations, and Pulse
Intelligence. Commands, configuration keys, image names, API fields, and
product identifiers remain untranslated in localized guides.

The local guides below are shipped with this installation. Links labelled
**GitHub** or **online** open online resources in a new tab and need network access; their
current content can differ from your installed version.

**Need help with a failure?** Read the
[safe reporting guidance](TROUBLESHOOTING.md#-getting-help) before sharing
evidence. A second reproduction or diagnostics export is not required; keep
the original evidence if another attempt could interrupt workloads or send
duplicate notifications. GitHub reports and attachments are public: review
them locally and keep credentials and private details out.

## Start here

- [Install Pulse](INSTALL.md) — signed Proxmox/Linux installation, Docker,
  Docker Compose, Kubernetes, and first-run setup.
- [Production deployment and security](PRODUCTION_SECURITY.md) —
  least-privilege Proxmox setup, root-agent boundaries, discovery, supply-chain
  verification, plan limits, scale evidence, and a rollout checklist.
- [Releases and update channels](RELEASE_PROCESS.md): choosing Stable or Preview,
  beta and RC expectations, and how releases are tested and promoted.
- [Configure Pulse](CONFIGURATION.md) — authentication, notifications,
  discovery, retention, and system settings.
- [Deployment models](DEPLOYMENT_MODELS.md) — data locations, lifecycle, and
  differences between supported deployment paths.
- [Troubleshooting](TROUBLESHOOTING.md) and [FAQ](FAQ.md) — common failures,
  diagnostics, and operator questions.
  Go straight to [Stalled dashboard or stale readings](TROUBLESHOOTING.md#health-is-green-but-the-dashboard-is-stalled),
  [Platform stale-reading banners](UNIFIED_RESOURCES.md#platform-stale-reading-banners),
  [Saved settings access](TROUBLESHOOTING.md#signed-in-but-saved-infrastructure-settings-are-unavailable),
  [Agent reinstall token conflict](UNIFIED_AGENT.md#commands-enabled-but-remote-control-blocked),
  [Backup and guest safety](VM_DISK_MONITORING.md#backup-safety),
  [Un-muting a PBS server](PBS.md#un-muting-an-api-only-pbs-server),
  [Missing TrueNAS readings](TRUENAS.md#stale-truenas-data), or
  [Missing alert notifications](TROUBLESHOOTING.md#test-succeeds-but-real-alerts-are-missing).

Localized getting started guides: [Deutsch](i18n/de/README.md) ·
[Español](i18n/es/README.md) · [Français](i18n/fr/README.md)

## Platforms and agents

- [Proxmox Backup Server](PBS.md)
- [Proxmox Mail Gateway](MAIL_GATEWAY.md)
- [Docker and Podman](DOCKER.md)
- [Kubernetes and Helm](KUBERNETES.md)
- [TrueNAS SCALE and CORE](TRUENAS.md)
- [Unified Agent](UNIFIED_AGENT.md)
- [Agent security](AGENT_SECURITY.md)
- [VM disk monitoring](VM_DISK_MONITORING.md)
- [ZFS monitoring](ZFS_MONITORING.md)
- [Temperature monitoring](TEMPERATURE_MONITORING.md)

VMware vSphere support is early access. Current builds expose dedicated
vSphere inventory and recovery context, but operators should validate the
integration against their own vCenter before production use.

## Monitoring and operations

- [Set up alerting](ALERTING.md): rules, destinations, delivery checks,
  acknowledgement, snooze, recovery, and an independent watchdog for Pulse.
- [Check websites, services and devices](AVAILABILITY.md): local checks,
  Pro and Business remote observation locations, and what each check can establish.
- [See everything on one map](MAP.md): what the map draws, how apps are
  recognised, and how to add your router, switch or access point.
- [Metrics history](METRICS_HISTORY.md)
- [Recovery data](RECOVERY.md)
- [Webhooks](WEBHOOKS.md)
- [Automatic updates](AUTO_UPDATE.md)
- [Centralized agent management](CENTRALIZED_MANAGEMENT.md) (Pro / Business)
- [Unified resources](UNIFIED_RESOURCES.md)
- [Operational trust model](OPERATIONAL_TRUST.md)
- [Live demo (online)](https://demo.pulserelay.pro) — generated sample data,
  not a real deployment.

## Pulse Intelligence

- [Patrol: a short guide](PATROL.md): what is on, what you turn on, and how to stop it.
- [Patrol and external-agent overview](AI.md)
- [Patrol architecture](PATROL_ARCHITECTURE.md)
- [Patrol modes and safety](AI_AUTONOMY.md)
- [Pulse Assistant deep dive](ASSISTANT_ARCHITECTURE.md)
- [Shared AI runtime safety model](ASSISTANT_SAFETY.md)
- [External agent HTTP and MCP substrate](AGENT_SUBSTRATE.md)
- [Walkthrough: what happened overnight on my Proxmox and Docker fleet?](WHAT_HAPPENED_OVERNIGHT.md)

Patrol watch-only analysis is available on Community with a local model or the
operator's own provider. Investigation and governed fixes require the relevant
Pro or Business capabilities.

## Security, privacy, and access

- [Production deployment and security](PRODUCTION_SECURITY.md)
- [Security review scope](SECURITY_REVIEW.md)
- [Authentication and credential storage review packet](security-review/AUTH_CREDENTIAL_REVIEW.md)
- [Security guide](../SECURITY.md)
- [Privacy and telemetry disclosure](PRIVACY.md)
- [OIDC and SSO](OIDC.md)
- [Proxy authentication](PROXY_AUTH.md)
- [Role-based access control](RBAC.md) (Pro / Business)
- [Audit logging](AUDIT_LOGGING.md) (Pro / Business)
- [Reverse proxy configuration](REVERSE_PROXY.md)
- [Code-signing policy](CODE_SIGNING_POLICY.md)

## Plans and managed access

- [Plans and entitlements](PULSE_PRO.md) (Community, Pro, Business, and continuing Relay subscribers)
- [Relay and Pulse Mobile retirement](RELAY.md) (retiring on 31 March 2027)
- [Pulse Cloud (hosted)](CLOUD.md)
- [Multi-tenant organizations](MULTI_TENANT.md) (Enterprise/custom)
- [Pulse for MSPs](MSP.md) (Pulse Cloud hosted 14-day trial and self-hosted provider-hosted evaluation)

Pulse Cloud is open to managed service providers. It is not generally available
for individual installations, which run Pulse on their own server.

## Development and reference

- [REST API](API.md)
- [Architecture](../ARCHITECTURE.md)
- [Contributing](../CONTRIBUTING.md)
- [Published release notes (GitHub)](https://github.com/rcourtman/Pulse/releases)
- [Development transparency disclosure](AI_TRANSPARENCY.md)

Detailed design notes and dated migration specifications may remain in this
directory for maintainers, but they are not operator setup guides unless they
are linked from the sections above.

## Previous versions and migrations

- [Upgrade from Pulse v5](UPGRADE_v6.md): migration prerequisites, rollback,
  agent continuity, and post-upgrade checks.
- [Upgrade from v4 to v5](UPGRADE_v5.md)
- [Retired unified-navigation migration](MIGRATION_UNIFIED_NAV.md) — historical
  context only; current Pulse uses platform-shaped navigation.
- [Move a Pulse installation](MIGRATION.md)

Found a bug? Use the [issue forms](https://github.com/rcourtman/Pulse/issues/new/choose).
For setup questions, use [GitHub Discussions](https://github.com/rcourtman/Pulse/discussions).
