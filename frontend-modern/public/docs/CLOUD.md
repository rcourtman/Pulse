# Pulse Cloud (Hosted)

> **Availability:** Pulse Cloud is not generally available. Ordinary self-hosted Pulse remains the primary installation path, and MSP and Enterprise access are explicit commercial paths rather than defaults in self-hosted setup.

Pulse Cloud is the hosted version of Pulse. It is a fully managed monitoring instance that runs in the cloud so you don't have to self-host.

Pulse Cloud is for hosted Pulse environments. Individual single-tenant Pulse Cloud is not generally available. For managed service providers, **Pulse Cloud hosted MSP** is live with a 14-day free trial at [cloud.pulserelay.pro/cloud/msp/signup](https://cloud.pulserelay.pro/cloud/msp/signup) and provider portal at [cloud.pulserelay.pro/portal](https://cloud.pulserelay.pro/portal) alongside the self-hosted provider-hosted MSP control plane (see [MSP.md](MSP.md)). Both MSP options run one isolated Pulse runtime per client workspace, capped at Scale (40 client workspaces) with no larger MSP plan today.

## How It Works

1. **Sign up** at the Pulse Cloud portal.
2. **Connect your agents** — install the Pulse agent on your infrastructure pointing to your cloud URL.
3. **Monitor:** access your dashboard from any browser on desktop or phone.

Each Cloud account gets a dedicated, isolated Pulse instance with its own subdomain (e.g., `yourname.cloud.pulserelay.pro`).

## Features

Pulse Cloud includes everything in the **Pro** plan, plus:

| Feature | Description |
|---|---|
| **Fully managed hosting** | No server to manage, no updates to apply |
| **Automatic updates** | Your instance is always on the latest version |
| **Automatic backups** | Daily encrypted backups with 7-day retention |
| **Dedicated instance** | Your data runs in an isolated container — not shared with other tenants |
| **Wildcard TLS** | HTTPS with auto-renewing certificates |
| **Mobile web access** | Open your Pulse dashboard in any phone browser over HTTPS |

### Cloud Enterprise (Add-On)

For organisations that need internal multi-organization management under one owner:

| Feature | Capability Key |
|---|---|
| Multi-Tenant Mode | `multi_tenant` |
| Multi-User Mode | `multi_user` |
| Hosted Capacity Policy | `unlimited` |

See [Plans & Entitlements](PULSE_PRO.md) for the full feature matrix.

Cloud Enterprise shared-process organizations are for one owner separating internal sites, departments, or environments. They are not the default MSP model for unrelated customer businesses.

## Getting Started

### 1. Create Your Account

For **Pulse Cloud hosted MSP**, start a 14-day free trial at [cloud.pulserelay.pro/cloud/msp/signup](https://cloud.pulserelay.pro/cloud/msp/signup) on Solo (up to 3 client workspaces), Starter (5), Growth (15), or Scale (40). Signup shows the renewal terms before Stripe checkout, requires a card up front (cancel before the trial ends to pay nothing), and provisions your first client workspace automatically as part of your plan quota. You can enter an optional **First workspace label** (such as a site alias) separate from your company name, or leave it blank to use your company name. Stripe receives that label. After checkout, open the emailed sign-in link, open your first workspace, and select **Install agents** (on the Proxmox VE node for VM inventory, and on Proxmox Backup Server for backups).

### 2. Connect Agents

Once your instance is running, open **Settings → Infrastructure → Install on a
host** in your cloud dashboard and choose the target platform and collector
profile. Run the installer on the host being monitored, not inside the hosted
Pulse server.

For manual setup, follow the [private-file installation steps](UNIFIED_AGENT.md#private-file-installation-linux-macos-and-nas)
(or the Windows section in that guide), replacing `https://pulse.example.com`
with your instance's HTTPS address in both the download and install commands.
Save the agent token in a private file and pass only its path with
`--token-file`; never paste a token into command arguments, a URL or a report.
Download the agent installer from your own instance's `/install.sh`, stop if
the download fails, and inspect the saved script before running it. Keep TLS
verification enabled; do not pipe an unchecked response into a privileged shell
or substitute the top-level GitHub server installer.

If an agent reinstall is refused because an older unexpired token is still bound
to that agent ID, check the server warning for `bound_by_token_ids` and
`bound_by_token_names` (never raw token secrets). Open **Settings → Security →
API Access** and revoke the superseded token so the running agent is admitted on
its next reconnect, without recreating the workspace or rotating unrelated
tokens. See
[Commands enabled but remote control blocked](UNIFIED_AGENT.md#commands-enabled-but-remote-control-blocked).

### 3. Add Proxmox / TrueNAS Connections

Add your Proxmox VE, PBS, PMG, or TrueNAS systems via **Settings → Infrastructure** (**Add infrastructure**). For Proxmox VE and Proxmox Backup Server hosts on private networks, hosted Pulse Cloud workspaces use outbound Pulse agents and zero-VPN Proxmox/PBS proxying rather than inbound firewall ports (see [MSP Multi-Client Management](MSP.md)).

Hosted Pulse Cloud workspaces refuse direct outbound connections, availability checks, address probes, and SMTP targets pointing to private networks, loopback, link-local, cloud metadata, or shared/special-use internal ranges (`100.64.0.0/10` such as carrier-grade NAT or Tailscale overlays, `192.0.0.0/24`, `198.18.0.0/15`, and `240.0.0.0/4`). External watchdog (dead-man switch) ping URLs (`/api/alerts/deadman`, HTTP `403` without saving) enforce those same hosted-tenant refusals in addition to the unconditional cloud metadata floor, and importing a configuration backup (`POST /api/config/import`) holds `deadMan.pingUrl` to the same policy, refusing the entire archive with HTTP `403` (`Backup not imported.`) before staging anything when it points at a blocked address. Alert webhooks, Apprise HTTP endpoints, and Cloud Companion off-site webhooks also enforce the shared cloud metadata and credential endpoint floor ahead of **Allowed Private IP Ranges for Webhooks** at both URL validation and dial time, and Cloud Companion off-site webhooks refuse private, loopback, link-local, and shared/special-use internal ranges. AI `fetch_url` enforces the same unconditional cloud metadata floor with pre-connect pinned-IP dialing. Hosted Pulse Cloud also ignores `PULSE_SSO_TRUSTED_ORIGINS`, so SSO providers must be reachable on public endpoints rather than loopback or link-local addresses. Use outbound Pulse agents for private or overlay-network infrastructure, and public endpoints for direct checks, External watchdog pings, SSO, or SMTP.

### 4. Phone Alerts and Existing Mobile Pairings

Pulse Mobile is being retired on 31 March 2027, and Relay is no longer sold. For alerts on your phone, add an **ntfy**, **Gotify**, or **Pushover** destination under **Alerts → Notifications**, and open your Cloud URL in your phone's browser. Existing paired phones remain managed under **Settings → Security → Pulse Mobile** (`/settings/system-relay`) until 31 March 2027.

### Monitoring Workspace Health in the Portal

In the hosted Pulse Account portal ([cloud.pulserelay.pro/portal](https://cloud.pulserelay.pro/portal)), each active client row in **Clients** shows how recently a reporting agent checked in (`Last agent <age>`) alongside workspace **Setup**, **Alerts**, and **Health** status. When control-plane health checks stop updating for more than 5 minutes, the portal flags the workspace as **Stale** (for example, `Stale · 8m`) and moves it into **Review** instead of showing green **Healthy**. Opening a client in **Client onboarding** shows the latest health-check age, reporting-agent check-in recency, and an **Active alerts** tile with its as-of recency. Under **Alerts and reports**, use **Open alerts** (`/alerts`), or **Set up alerts** (`/alerts/notifications`) when a workspace has no active alerts and no configured alert routes, alongside **Open reports** (`/settings/support/reporting`) to jump directly into the client workspace. In **Access**, pending team invitations display a **Pending** badge so unaccepted invites stand out from active members on desktop and phone. Client health-check staleness, recency ages, onboarding diagnostics, and provider plan expiry windows (`plan.expires_at`) anchor to the control plane's live non-cached HTTP `Date` clock rather than the browser's local clock so workstation clock skew does not mark healthy workspaces stale or expire active plans early, while local 60-second reload cooldowns keep using local elapsed time.

## Data & Privacy

- Your monitoring data runs in an **isolated container** — no shared databases.
- Data is stored encrypted at rest.
- Backups are automated and encrypted.
- **Create Backup** in **Settings → System → Recovery** downloads an encrypted
  configuration export, not a complete copy of the hosted installation. Check
  the [migration scope](#migrating-tofrom-cloud) before relying on it for a move.
- See [Privacy](PRIVACY.md) for full details.

## Billing

Pulse Cloud billing is handled by Stripe. You can manage your subscription from the Cloud portal:

- View current plan and usage
- Update payment method
- Cancel or change plans

## Migrating To/From Cloud

**Create Backup transfers only the included configuration, not the full
installation.** Metrics and audit history, incidents and queued notifications,
server-side agent inventory and enrolment state, profiles and assignments are
not included. Neither are TrueNAS, vSphere and Machine Availability connections,
local login credentials or deployment overrides. Contents depend on the
exporting version; see the [configuration-transfer scope](MIGRATION.md#configuration-transfer)
for the complete account. Imported API-token records do not reveal the original
tokens or establish that every agent is admitted.

Hosted automatic backups and this downloaded export are different things. If
you need excluded state, retain the source and establish a recoverable,
[consistent full-state backup](MIGRATION.md#full-state-recovery) before moving.
Do not assume access to the hosted filesystem or that a hosted backup can be
restored into your self-hosted installation. Do not mix encrypted files and keys
from different installations. Keep exports, passphrases and credentials private.

Import can activate monitoring and notification settings. Use an isolated trial
where available; if the hosted destination cannot be isolated, arrange a
single-active cutover before importing and retain independent monitoring during
the pause. Browser administrator access does not grant hosted filesystem or
service-control access. If a necessary hosting-side operation is unavailable,
stop before importing rather than cancel the source or run two connected copies.

### Self-Hosted → Cloud

1. Keep the self-hosted source intact and preserve the separate full-state
   backup if you need its history or excluded state.
2. Set up destination-local administrator access on Cloud. Keep the trial
   destination isolated from monitored systems, agents and notification
   destinations so two instances do not send duplicate alerts or remote actions.
3. **Export** from the source through **Settings → System → Recovery → Create
   Backup**, using a strong, unique passphrase stored separately. If Cloud
   already has useful configuration, export it first. **Restore Configuration →
   Restore Backup** replaces the included settings and API-token records. It
   does not merge them. If the exported archive includes a private-network
   External watchdog ping URL or another destination blocked by hosted tenant
   outbound policy, Cloud refuses the entire import with HTTP `403` (`Backup not
   imported.`) without changing existing settings.
4. Re-create the excluded connections and settings you need. Retarget existing
   agents using the [address-change procedure](UNIFIED_AGENT.md#moving-pulse-to-a-new-address),
   not by uninstalling or re-enrolling them. It preserves the saved identity and
   credential; use the procedure supported by that host's platform.
5. Complete the [cutover checks](#verify-the-move-before-retiring-the-source)
   before retiring the self-hosted source.

### Cloud → Self-Hosted

1. Keep the Cloud instance available until validation is complete; do not
   cancel it or discard the source merely because an export succeeded. Establish
   recovery for any excluded state you need before proceeding.
2. Install Pulse on your own server using the [Install Guide](INSTALL.md).
   Set up destination-local administrator access and keep the trial isolated
   from monitored systems, agents and notification destinations.
3. **Export** from Cloud through **Settings → System → Recovery → Create
   Backup**. Keep its passphrase separately and privately. Export any existing
   destination configuration first, then use **Restore Configuration → Restore
   Backup** there. Import replaces the included settings and API-token records,
   not a merge.
4. Re-create excluded connections and settings, and verify your Pro licence
   separately if using Pro self-hosted. Retarget existing agents with the
   [address-change procedure](UNIFIED_AGENT.md#moving-pulse-to-a-new-address),
   preserving their identity and private credential rather than creating a
   replacement token just for the move.
5. Complete the checks below before retiring the Cloud source.

### Verify the move before retiring the source

- Verify destination-local login, imported SSO mappings and the new callback
  address. Imported settings do not override every deployment-managed value.
  OIDC discovery, JWKS key refreshes, token exchanges, and token refreshes use a
  15-second per-request HTTP client timeout on both default and custom CA bundle
  clients, so a stalled IdP endpoint fails after 15 seconds and retries on the
  next sign-in without restarting Pulse. On self-hosted destinations where a
  same-host SSO provider is reachable only over loopback or a link-local host
  gateway (such as rootless Podman `169.254.1.1`), set
  `PULSE_SSO_TRUSTED_ORIGINS` to the provider's exact `https://` origin (and add
  its host to `NO_PROXY` when `HTTP_PROXY` or `HTTPS_PROXY` is set). Hosted
  Pulse Cloud ignores `PULSE_SSO_TRUSTED_ORIGINS`. Cloud metadata and credential
  endpoints remain blocked ahead of every allow flag. See
  [OIDC and SSO](OIDC.md).
- Keep HTTPS verification enabled for both the new installer download and the
  agent connection. An old endpoint's custom CA or certificate pin is not
  automatically trust for the new endpoint; follow the retargeting guide.
- Check fresh ordinary reports and agent admission at the destination, not
  just cached rows or a successful import. Re-create profiles and assignments
  before enabling remote actions. Missing history after configuration-only
  transfer does not prove collection failed.
- Check every expected platform and your existing notification delivery
  evidence without running two instances against the same destinations. Do
  not induce alerts, replay a queue or run a workload action merely to test the
  move; importing settings does not transfer queued notifications.
- If an import reports a reload/apply failure, settings may already have been
  written. Preserve both instances and inspect the error before repeating it.
  If validation fails, stop the trial destination before returning traffic to
  the intact source, check agent URLs and avoid two active writers.

See the [Migration Guide](MIGRATION.md#cut-over-and-verify) for the complete
cutover and recovery procedure. A successful configuration import is not proof
of full recovery.

## FAQ

### Can I use my own domain?

Custom domains are not supported. Cloud instances use `*.cloud.pulserelay.pro` subdomains.

### Is my data shared with other users?

No. Each Cloud account runs in a dedicated, isolated container with its own data directory.

### What happens if I cancel?

Your data is retained for 30 days after cancellation. You can export your configuration at any time before deletion.

### Can I switch between Cloud and self-hosted?

You can transfer the included configuration using the workflow above. It is
not a full installation copy: history, some connections and agent enrolment
state need separate handling. Verify the destination before retiring the source.

## See Also

- [MSP Multi-Client Management](MSP.md): hosted Pulse Cloud MSP and self-hosted provider-hosted control plane setup
- [Plans & Entitlements](PULSE_PRO.md): feature comparison across Community, Pro, Business, Enterprise, legacy Relay/Pro+, and Cloud
- [Installation (Self-Hosted)](INSTALL.md) — self-hosted installation guide
- [Relay / Mobile Access](RELAY.md): retirement schedule and existing paired-phone guidance
- [Multi-Tenant](MULTI_TENANT.md), Enterprise/internal multi-organization mode
