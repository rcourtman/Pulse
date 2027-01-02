# Pulse for MSPs (Provider Operations Guide)

This guide covers running Pulse as a managed service provider: one central
deployment monitoring multiple client estates, with per-client isolation,
alert routing, and reporting. It assumes you have read
[DEPLOYMENT_MODELS.md](DEPLOYMENT_MODELS.md) for the deployment-model overview.

## Deployment models

**Pulse Cloud hosted MSP.** Prefer not to manage your own control-plane host,
wildcard TLS, Docker socket proxy, and backups? Start a 14-day free hosted
trial at [cloud.pulserelay.pro/cloud/msp/signup](https://cloud.pulserelay.pro/cloud/msp/signup)
on Solo (up to 3 client workspaces), Starter (5), Growth (15), or Scale (40).
Signup shows the renewal terms before Stripe checkout, requires a card up front
(cancel before the trial ends to pay nothing), and provisions your first client
workspace automatically as part of your plan quota. You can enter an optional
**First workspace label** (such as a site alias) separate from your company
name, or leave it blank to use your company name. Stripe receives that label.
After checkout, open the emailed sign-in link, open your first workspace, and
select **Install agents** (on the Proxmox VE node for VM inventory, and on
Proxmox Backup Server for backups).
Pulse Cloud runs the same isolated container-per-client architecture and
provider portal (`https://cloud.pulserelay.pro/portal`), paired with outbound
agent collection and zero-VPN Proxmox/PBS proxying.

**Provider-hosted MSP (self-hosted).** A control plane runs one isolated Pulse
runtime per client workspace. Alerts, webhook destinations, branded report
settings, and metrics stay inside the client runtime;
duplicate hostnames across clients never collide because they never share a
runtime namespace.

The canonical install is the `deploy/provider-msp/` deploy bundle in the Pulse
repository: a Docker Compose stack
(Traefik ingress with wildcard TLS, a hardened Docker socket proxy, and the
control plane), a guided `setup.sh` for fresh hosts, `upgrade.sh` for
backup-gated upgrades, and `run-install-proof.sh` for an end-to-end fresh
install proof. `.env.example` in that directory doubles as the operator
runbook. Start there rather than wiring containers by hand; among other
things the compose stack provides the `pulse.provider-msp.role=traefik` and
`pulse.provider-msp.role=control-plane` container labels that client
workspace provisioning requires for isolated tenant networking, and it
terminates TLS — the management portal sets a `__Host-` (HTTPS-only) session
cookie, so the portal does not work over plain HTTP.

Day-2 operations run through the `pulse-control-plane` binary (via
`sudo docker compose run --rm control-plane …` from `/opt/pulse-provider-msp`):

```bash
pulse-control-plane provider-msp bootstrap --account-name "Your MSP" --owner-email you@example.com
pulse-control-plane provider-msp status
pulse-control-plane provider-msp backup create
pulse-control-plane provider-msp backup verify <archive>
pulse-control-plane provider-msp recover   # recreate missing or failed client runtimes from their data
pulse-control-plane provider-msp preflight # pre-install environment checks
```

### Pausing and deleting a client

In the portal, owners and admins have two actions under **Manage client**:

- **Pause client** blocks opening the client from the portal and stops its health
  checks, automatic restarts and upgrades. Its data and history stay, and its
  agents keep reporting. Select **Resume client** to go back. If you upgraded in
  the meantime, run `upgrade.sh --rollout-tenants` again to move it too.
- **Delete client** removes the client's runtime and stops its monitoring. It
  cannot be undone in the portal, and `provider-msp recover` skips deleted clients.
  The client's data stays on the host, and in earlier backups, until you remove it.

To refuse a client's sign-ins and agents, suspend its organization instead. The
portal then shows the client as suspended.

### Suspending an organization

A suspension keeps an organization's data but refuses its members and agents. It
is separate from pausing a workspace in the portal. Resuming a workspace does not
lift one. Client workspaces have no administrator sign-in, so set and lift
suspensions on the host:

```bash
cd /opt/pulse-provider-msp

# List suspended organizations. Add --all to see every organization
sudo docker compose run --rm control-plane suspension list

# Suspend a workspace's organization, or lift its suspension
sudo docker compose run --rm control-plane suspension set --tenant-id <tenant-id> --reason "Requested by client"
sudo docker compose run --rm control-plane suspension lift --tenant-id <tenant-id>
```

If a workspace holds more than one organization, add `--org-id` with the ID that
`suspension list` shows. New requests follow a change at once, without a restart, and
pages that are already open stop updating within about 15 seconds. Anyone who opens
or reloads the workspace sees a page saying the client is suspended. Agents keep
trying and report again by themselves once the suspension is lifted.

The list also shows organizations that are waiting to be deleted. To keep one, add
`--cancel-deletion` to `suspension lift`. If the list ends with an error, it names
what it could not read, so check those before you rely on it. Pulse prints each
change but keeps no history of them, so save the output if you need a record.

### Portal sign-in and sessions

The management portal signs you in with one-time links, not passwords. With
no email provider configured (the bundle default), the portal cannot send
those links itself; the sign-in page says so and points at the host command
that prints one:

```bash
cd /opt/pulse-provider-msp   # setup.sh keeps .env here, readable by root only

# Owner sign-in link (also safe to re-run any time; it never duplicates the account)
sudo docker compose run --rm control-plane provider-msp bootstrap \
  --account-name "Your MSP" --owner-email you@example.com

# Sign-in link for an invited teammate
sudo docker compose run --rm control-plane provider-msp portal-link --email teammate@example.com
```

Teammates are invited from the portal Access tab. Without an email provider
the invitation email is not sent, so print their first sign-in link with
`portal-link` after inviting them. To let the portal send sign-in links and
invitations itself, set `RESEND_API_KEY` (plus `PULSE_EMAIL_FROM` and
`PULSE_EMAIL_REPLY_TO`) in `.env` and restart the control plane.

Membership changes in the portal propagate into every client workspace
organization record first. Removing a teammate or lowering their role revokes
or reduces their workspace authority immediately, while promoting or
re-inviting them syncs workspace access cleanly. Once an account has members,
the stored checkout contact email cannot re-seed a removed member through a
tenant-bound sign-in link.

Portal sessions last 7 days on provider-hosted control planes; override with
`CP_SESSION_TTL` (Go duration, e.g. `12h`, `168h`).

On **Pulse Cloud hosted MSP** (`https://cloud.pulserelay.pro`), visiting `/`
redirects to `/portal` (and both `/cloud/msp/signup` and its completion page
link directly to `/portal`), where the portal emails one-time sign-in links
automatically. Sign-in links expire after 15 minutes or on first use. Opening an
expired or already-used link redirects browsers to `/portal?auth=expired` with a
notice prompting you to request a fresh link. Inside `/portal`, the **Clients**
and **Billing** tabs display your hosted plan name, status badge (`Trial`,
`Active`, `Past due`, or `Canceled`), active client workspace quota usage, and
trial-end or renewal date. When a hosted MSP account reaches its client limit,
**Add client** is disabled and an **Upgrade plan** shortcut opens **Billing** to
switch across Solo, Starter, Growth, or Scale in Stripe Customer Portal (using
the dedicated MSP billing portal configuration when set). Each active client row
in **Clients** also shows how recently a reporting agent checked in and flags
the workspace as **Stale** (requiring review instead of showing green
**Healthy**) when control-plane health checks stop updating for more than 5
minutes, with both ages shown in **Manage client**. Client health-check
staleness, recency ages, and provider plan expiry windows are anchored to the
control plane's live HTTP `Date` clock rather than the browser's local clock so
workstation clock skew does not mark healthy clients stale or hide stalled
checks. Inside every hosted
client workspace, a top-left **Portal** link (`cloud_portal_url`) returns to the
hosted Pulse Account portal.

A client workspace has no password of its own. You open it from the portal, and the
link the portal makes works once and for 60 seconds. If you follow an old link, or
your workspace session has ended (24 hours, or when you sign out), the workspace shows
a **Go to the portal** button instead of a password form.

Each client runtime is a normal Pulse instance, so it connects to that
client's infrastructure with the standard methods: agents push over HTTPS for
hosts, and Proxmox/PBS polling reaches across networks either through your
existing VPN or tunnel to the client site or through the zero-VPN
[outbound agent proxy](#connecting-proxmox-or-pbs-without-a-vpn-outbound-agent-proxy).

**Shared-process organizations (alternative).** One Pulse process serves
multiple organizations with isolated data directories, org-bound tokens, and
per-org alert/webhook/notification state. This is documented in
[MULTI_TENANT.md](MULTI_TENANT.md) and gated by `PULSE_MULTI_TENANT_ENABLED=true`
plus a licence carrying the `multi_tenant` capability. It is designed for one
owner separating internal estates (sites, departments, environments); the
isolated-runtime model above is the canonical choice for separate customer
businesses.

## Network topology and ingress isolation

The provider bundle serves each client's UI and agent check-in on one HTTPS
address, through Traefik on ports 80 and 443. It has no separate agent port yet,
so limit who can reach those addresses: your staff network plus each client's
VPN or egress range. Agent tokens carry report-only scopes and cannot sign in or
manage the workspace.

The rest of this section applies to a single Pulse instance or a shared-process
install you run yourself, not to the bundle.

Run the management UI and agent check-in on separate, separately firewalled
ports. See [Split-Port Agent Ingest](CONFIGURATION.md#split-port-agent-ingest-network-isolation)
for the full reference.

```bash
FRONTEND_PORT=7655              # management UI + API: private network / VPN only
PULSE_AGENT_INGEST_PORT=7656    # agent reports + command/control: reachable from client sites
PULSE_AGENT_CONNECT_URL=https://agents.example.com:7656
```

Firewall baseline:

| Surface | Port | Reachable from |
|---------|------|----------------|
| Management UI + API | `FRONTEND_PORT` (7655) | Provider staff network / VPN only |
| Agent control plane | `PULSE_AGENT_INGEST_PORT` (7656) | Client sites (or client VPN tunnels) |
| Prometheus metrics | 9091 | Provider monitoring network only |

The dedicated agent port serves only the report/config, command WebSocket,
version, and bootstrap routes documented in
[Split-Port Agent Ingest](CONFIGURATION.md#split-port-agent-ingest-network-isolation);
login and management APIs return `404`. Report and command access use separate
least-privilege scopes (`agent:report` and `agent:exec`) on the same
host-bound enrollment token. Token scope, immutable command-session binding,
and port isolation are independent layers.

If agents reach the central server over per-client VPN tunnels instead of the
public internet, the same split still applies: expose only the agent port into
the tunnels and keep the management port out of them.

### Outbound boundaries (hosted vs self-hosted MSP)

Tenant outbound connections follow different rules depending on whether the
control plane runs on Pulse Cloud or on your own host:

- **Pulse Cloud hosted MSP (`PULSE_HOSTED_MODE`):** Tenant connections,
  availability checks, address probes, SMTP targets, and External watchdog
  (dead-man switch) ping URLs (`/api/alerts/deadman`, returning HTTP `403`
  without saving) refuse private networks
  (`RFC 1918`, `fc00::/7`), loopback, link-local, shared and special-use
  internal ranges (`100.64.0.0/10` such as CGNAT/Tailscale, `192.0.0.0/24`,
  `198.18.0.0/15`, `240.0.0.0/4`), cloud metadata and platform-credential
  endpoints (`169.254.169.0/24`, `169.254.170.0/24`, `fd00:ec2::/64`,
  `fd20:ce::254`, `100.100.100.200`, `192.0.0.192`, `168.63.129.16`,
  `metadata.google.internal`, `metadata.goog`), and IPv6 transition addresses
  embedding any blocked IPv4 destination. Configuration backup imports
  (`POST /api/config/import`) hold Proxmox connections, SMTP servers, and
  External watchdog (`deadMan.pingUrl`) ping URLs to the same policy, refusing
  the entire archive with HTTP `403` (`Backup not imported.`) before staging
  anything when any target violates it. Use outbound agent reporting and the
  zero-VPN [outbound agent proxy](#connecting-proxmox-or-pbs-without-a-vpn-outbound-agent-proxy)
  rather than direct private-IP polling.
- **Provider-hosted MSP and self-hosted shared-process organizations:** Private
  and overlay networks remain reachable through your VPN or tunnel (including
  LAN External watchdog receivers and self-hosted tenant backup imports), while
  tenant administrators remain blocked from loopback, link-local, and those
  cloud metadata and credential endpoints on both live settings and
  `POST /api/config/import` (including `deadMan.pingUrl`).
- **OIDC and SAML identity-provider fetches:** OIDC discovery, JWKS key
  refreshes, token exchanges, and token refreshes apply a 15-second per-request
  timeout on both default and custom CA clients. On self-hosted deployments, an
  operator can allow specific exact `https://` loopback or link-local origins
  with `PULSE_SSO_TRUSTED_ORIGINS` (see
  [Outbound network boundaries for IdP fetches](OIDC.md#outbound-network-boundaries-for-idp-fetches)).
  In hosted Pulse Cloud workspaces, `PULSE_SSO_TRUSTED_ORIGINS` is ignored and
  IdP fetches keep the default outbound boundary.

### Validation checklist (run after setup, repeat after network changes)

Use your actual HTTPS addresses and keep certificate verification enabled.
For a private CA, add `--cacert /path/to/trusted-ca.pem` using a CA you have
verified independently; do not bypass a certificate error with `--insecure`.
The examples make bounded **GET** requests, discard response bodies and print
only the HTTP status. They do not send notifications or change settings.

For the authenticated checks, prepare two separate private header files with
[the API token file procedure](API.md#api-token-recommended), substituting
`agent-header` and `org-a-header` for `api-header`. Keep the directory mode
`700` and files mode `600`, owned by the account running curl. Enter the token
only in your local editor, never in a shell command, URL or report. Each file
contains one `X-API-Token` header: the existing `agent:report` token in
`agent-header`, and an existing org-A token with `monitoring:read` in
`org-a-header`. Do not broaden scopes or create a privileged token just to run
these checks. Keep the files outside repositories, backups shared for support
and diagnostic exports; remove them locally when no longer needed.

Keep `--disable` first so a local curl configuration cannot enable tracing,
extra credentials or redirects. Do not add verbose/trace output or follow
redirects with these tokens. For the HTTP-status checks below, a TLS, DNS,
timeout or connection error is a **failed check**, not proof of isolation:
require curl exit **0** as well as the expected HTTP status. `000` is not an HTTP result. Do not use `--fail` for these
checks because the expected rejections are HTTP errors.

1. **Agent port excludes management surfaces.** Both must return `404`:

   ```bash
   curl --disable --silent --show-error --proto '=https' --connect-timeout 5 --max-time 10 \
     --output /dev/null --write-out '%{http_code}\n' https://agents.example.com:7656/ # 404
   curl --disable --silent --show-error --proto '=https' --connect-timeout 5 --max-time 10 \
     --output /dev/null --write-out '%{http_code}\n' https://agents.example.com:7656/api/login # 404
   ```

   When commands are enabled, also verify that `/api/agent/ws` reaches Pulse
   through the proxy. Agent Doctor reports the command channel as disconnected
   if telemetry is current but WebSocket admission is absent.

2. **Management port is not reachable from a client site.** From a client
   network (or through a client tunnel), a connection to `FRONTEND_PORT` must
   time out or be refused by your firewall — not answer. That observation alone
   does not distinguish a firewall from a DNS, TLS or server failure; confirm
   the same management endpoint works from the authorised staff network.

3. **Agent tokens cannot manage.** On an authentication-enabled instance, a
   request to a management endpoint with the agent token must be rejected:

   ```bash
   curl --disable --silent --show-error --proto '=https' --connect-timeout 5 --max-time 10 \
     --output /dev/null --write-out '%{http_code}\n' \
     --header "@$HOME/.config/pulse/agent-header" \
     https://pulse.internal:7655/api/notifications/webhooks # 401/403
   ```

4. **Cross-tenant isolation (shared-process mode only).** A valid token bound
   to org-A with `monitoring:read` must get `403` when targeting another
   organization AND when targeting the default org (a leaked client-site
   token must not read the provider's own estate):

   ```bash
   curl --disable --silent --show-error --proto '=https' --connect-timeout 5 --max-time 10 \
     --output /dev/null --write-out '%{http_code}\n' \
     --header "@$HOME/.config/pulse/org-a-header" --header 'X-Pulse-Org-ID: org-b' \
     https://pulse.internal:7655/api/alerts/active # 403
   curl --disable --silent --show-error --proto '=https' --connect-timeout 5 --max-time 10 \
     --output /dev/null --write-out '%{http_code}\n' \
     --header "@$HOME/.config/pulse/org-a-header" --header 'X-Pulse-Org-ID: default' \
     https://pulse.internal:7655/api/alerts/active # 403
   ```

   An expired or otherwise invalid token can give `401` before the tenant
   boundary is checked. First confirm that this same token can read
   `/api/alerts/active` in org-A through the private header-file method; do not
   count an authentication failure as cross-tenant acceptance.

   Keep your own monitoring estate in its own organization too, rather than
   in the default org, so every boundary in the instance is an explicit org
   boundary. For help, share only the check, redacted endpoint role, status and
   curl exit; never the header file, token, response body or trace.

## Connecting a client's Proxmox or PBS over your VPN

Most MSP estates pair one or two Proxmox nodes per client site with a
site-to-site VPN or tunnel back to the provider network. Proxmox and PBS are
**polled**: the client's Pulse runtime reaches out to the client-site API
(port `8006` for PVE, `8007` for PBS) — nothing at the client site connects
inbound to the runtime for this. That inverts the agent direction, so check
both paths in your firewall:

| Traffic | Direction | Port |
|---------|-----------|------|
| Proxmox/PBS polling | provider → client site, through the tunnel | 8006 / 8007 |
| Agent check-in (hosts) | client site → provider agent ingest | `PULSE_AGENT_INGEST_PORT` (7656) |

Per client, choose the intended network, trust and access before adding the
connection:

1. Route the client's PVE/PBS API address to the **client workspace's Pulse
   runtime**, through that client's tunnel. Reaching it from the Docker host
   is only a preliminary check: the runtime can have different routes, DNS
   and certificate trust. An HTTP response proves neither authenticated
   collection nor access to every cluster member. Keep the API behind the
   intended VPN and firewall; do not expose it publicly to bypass a routing
   problem.
2. Establish certificate trust through an independently trusted client console
   or administration channel. For a private CA, the **runtime** needs the
   intended CA chain and matching endpoint hostname; alternatively use an
   independently verified SHA-256 leaf fingerprint. Guided registration can
   capture and pin the certificate it first reaches, but **first-seen pinning
   does not independently authenticate the server**. Do not accept a suggested
   replacement solely from the failing connection, copy one member's pin to
   its peers, or disable verification. See [certificate trust and renewal](TROUBLESHOOTING.md#proxmox-or-pbs-certificate-validation-failed).
3. Choose a dedicated API identity restricted to the intended client resources.
   For PVE, `PVEAuditor` provides baseline inventory and metrics; optional guest
   reads can need additional privileges. With privilege separation enabled,
   effective access is the **intersection of the user and token permissions**
   at the affected resource path. Keep privilege separation enabled and do not
   modify the built-in role or widen access to other departments merely to
   silence errors. For PBS, use its [dedicated read-only token guidance](PBS.md#pbs-permissions).
4. If choosing guided PVE setup, have the client's administrator inspect it
   before execution. It is an **administrative change, not a read-only test**:
   it creates or updates the monitoring identity, token and ACLs at `/`, and
   can add `VM.GuestAgent.Audit` on PVE 9 (leaving `VM.GuestAgent.FileRead`
   ungranted because Proxmox cannot restrict guest file reads to a single path),
   or the broader legacy `VM.Monitor` fallback on PVE 8. An existing deliberately
   scoped token can be entered directly instead. Keep token secrets in the
   private setup prompt or connection form, never a command line or public
   report. Do not rerun setup or rotate a working token to diagnose a missing
   optional reading; [intentional optional denials](TROUBLESHOOTING.md#optional-proxmox-checks-return-403-repeatedly)
   can remain unavailable without granting more access.
5. Open the intended client's workspace (portal → workspace → **Open**) and
   add its connection under **Settings → Infrastructure**, using the
   tunnel-reachable endpoint and chosen trust and token. Check ordinary
   polling for each intended member and reading; **Test Connection** on the
   primary is not proof that all members or optional checks work. Keep
   unavailable readings distinct from measured zero. Preserve existing
   connections and credentials when a check fails; use the linked
   troubleshooting guidance rather than repeating setup.

During a backup, uncertain freeze/thaw or an unresponsive-guest incident,
defer setup, live tests and guest-agent probes. Follow [backup safety](VM_DISK_MONITORING.md#backup-safety)
first; this connection workflow is not guest recovery.

Because each client workspace is its own runtime, identical RFC1918
addresses across clients stay apart in Pulse's data, alerts and reports. The
network path does not: every runtime leaves through this host's routes, so
two clients that both use `192.168.1.0/24` need distinct addresses from the
provider side, for example a NAT mapping (netmap) on each client's tunnel.

### Connecting Proxmox or PBS without a VPN (outbound agent proxy)

When running hosted Pulse Cloud MSP or monitoring client sites without a
site-to-site VPN, install `pulse-agent` on a Proxmox VE or Proxmox Backup
Server host with `--enable-proxmox`. The agent connects outbound over HTTPS to
the client workspace and opens a dedicated read-only proxy WebSocket
(`/api/agent/proxmox-proxy/ws`, authorized by the standard `agent:report`
scope without enabling remote shell commands).

How the proxy stays minimal and safe:

- **Strictly read-only:** The agent only forwards HTTP `GET` requests under
  `/api2/json/...` to the local Proxmox VE (`https://127.0.0.1:8006`) or PBS
  (`https://127.0.0.1:8007`) API. Non-`GET` methods, path traversal, and
  non-`/api2/json/` paths are rejected locally before touching the API.
- **Local credential and TLS pinning:** The Proxmox API token stays on the
  client host (`0600` local token store) and local TLS verification pins the
  host's own `/etc/pve/local/pve-ssl.pem` or `/etc/proxmox-backup/proxy.pem`
  certificate fingerprint.
- **Zero overlapping-subnet conflict:** Because polling travels through each
  client's outbound agent (`proxyAgentId` on the node record), two clients with
  identical `192.168.1.x` LANs require no NAT mapping or VPN tunnel.

## Per-client alert routing

Configure notification destinations inside each client's scope — the client
runtime in the provider-hosted model, or the organization in shared-process
mode. A per-client Gotify server, Slack channel, or PSA endpoint only ever
sees that client's alerts.

Webhook targets on private IPs (a Gotify server reached over a VPN tunnel,
for example) are blocked by default for SSRF safety. Allow them once in
**Settings → System → Network → Webhook Security**; the allowlist is
instance-wide and applies to every organization, including ones created
later. Even when a private range is allowlisted, cloud metadata and platform
credential endpoints (`169.254.169.254`, `169.254.169.0/24`, `169.254.170.0/24`,
`fd00:ec2::/64`, `fd20:ce::254`, `100.100.100.200`, `192.0.0.192`,
`168.63.129.16`, `metadata.google.internal`, and `metadata.goog`, including
IPv4-mapped and NAT64/6to4/Teredo transition forms and resolved DNS answers)
remain refused ahead of the allowlist at both URL validation and dial time. A
provider opening a client runtime cannot reach system settings, so the
provider bundle can't send to private addresses yet. Use a public HTTPS endpoint.

Apprise command-line delivery is also limited to instance administrators,
because its targets run as the server. Inside a client runtime, use an Apprise
API server instead.

Alert emails from a client workspace name the client: the subject includes
`[Client name]` and the message has a **For** line. A custom subject prefix that
already contains the client's name is left as it is. The Slack, Discord, Teams,
Telegram and ntfy formats do not add the client's name, so use one channel per client,
or a **Generic** webhook with a custom message format and `{{.TenantName}}`.

Alert webhook payloads carry the firing tenant's identity (`{{.TenantID}}`,
`{{.TenantName}}`), so a single central PSA endpoint can also route by client.
Built-in webhook templates are included for **HaloPSA** (`halopsa`) and
**ConnectWise Manage** (`connectwise`), pre-populating client tags, severity
mapping, and deduplication keys. For custom ticket bridges, use the delivery
contract (stable severity/type fields, `X-Pulse-Event-ID` deduplication, and
HMAC-signed deliveries via `signingSecret`) documented in
[WEBHOOKS.md](WEBHOOKS.md).

In the provider-hosted model, client runtimes receive `PULSE_TENANT_ID` and
`PULSE_TENANT_NAME` (the workspace display name) from the control plane, so
payloads carry a human-readable client label automatically. A display-name
change applies on the client runtime's next rollout, which recreates the
container even when the image stays the same. Shared-process organizations
stamp the org ID and display name automatically.

## Per-client reports

Each client runtime (or organization) generates its own reports, scoped to
that client's resources. PDF performance reports name the client on the cover, and
scheduled report emails name it in the subject:

- **UI**: **Settings → Support → Data & Reports** (`/settings/support/reporting`).
- **API**: `POST /api/admin/reports/generate` (single resource),
  `POST /api/admin/reports/generate-multi` (up to 50 resources per report),
  returning PDF or CSV, and `GET /api/admin/reports/inventory/vms/export`
  (current-state CSV inventory of all VMs in the workspace). In shared-process
  mode, scope with `X-Pulse-Org-ID`
  or an org-bound token. Report generation uses `settings:read`. For
  single-resource and fleet PDF narration, an API token also needs
  `ai:execute` (or full access). Without it, the report still succeeds with a
  deterministic summary and no AI provider call; a single-resource PDF also
  explains the missing scope. Browser sessions and server-run schedules keep
  their existing narration behaviour. AI budgets still apply. GET and CSV
  never use AI narration: `GET /api/admin/reports/generate` with query
  parameters still returns a single-resource report without an AI-generated
  narrative.
- **Schedules**: `GET`/`POST /api/admin/reports/schedules`,
  `PUT`/`DELETE /api/admin/reports/schedules/{id}`, and
  `POST /api/admin/reports/schedules/{id}/run` (with optional `?retry=true` for
  a failed, retrying, or unconfirmed run window). Schedules choose weekly or
  monthly cadence, and deliver PDF or CSV output by email or to disk, depending
  on `kind`:
  - `resources` (the default): a PDF or CSV performance report targeting
    explicit resources (up to 50) and/or comma-separated resource tags.
  - `vm_inventory`: a current-state CSV inventory of all VMs in the workspace.
    Resource and tag filters are not supported.
  - `backup_health`: a completed-period PDF or CSV backup health report for VMs
    and system containers, with optional resource or tag filters (all VMs and
    containers when empty) and explicit `complete`, `incomplete`,
    `not_observed`, or `unavailable` history coverage. Rendering requires a
    Pulse Pro runtime with backup health reporting.
  - `patrol_digest`: emails the weekly "what Patrol did for you" summary for the
    whole workspace: runs, new and resolved issues, investigations, fixes, and
    estimated spend. Digest schedules are weekly and email-only, with scope,
    format (`email`), and attachments fixed by the server, and nothing is
    written to disk.

Report branding (logo + display name) supports a provider-wide default via
environment (`PULSE_REPORT_PROVIDER_BRAND_DISPLAY_NAME`,
`PULSE_REPORT_PROVIDER_BRAND_LOGO_PATH` or `..._LOGO_BASE64` +
`..._LOGO_FORMAT`) plus a settings-based override. In the provider-hosted
model, set it in the control plane's `.env` with the same names starting
`CP_REPORT_BRAND_` instead (for example `CP_REPORT_BRAND_DISPLAY_NAME`). A
changed default reaches existing clients on their next rollout, even when the
image stays the same. In the provider-hosted and
hosted Pulse Cloud MSP models each client runtime has its own settings, so the
override is per-client. In shared-process mode the settings override applies
instance-wide, so all organizations share one brand (usually yours). Branding
requires the `white_label` entitlement on the licence (included on self-hosted
Business, MSP, and Enterprise licences). Entitled instance administrators, and entitled org owners inside hosted MSP
workspaces (via `PUT /api/runtime/branding`, while instance-admin server
controls remain hidden), can edit the settings-based display name and bounded
inline PNG, JPEG, or GIF under **Settings → System → General → Appearance**. That override is used by both generated reports and the
authenticated application header, and the browser title follows the configured
display name. Without the entitlement, the runtime returns and renders the
built-in Pulse identity even if branding settings remain stored.

Scheduled reports are tenant-local. In provider-hosted MSP, each client
runtime stores its own schedules in `report_schedules.json`, writes generated
file-backed outputs under `reports/generated/` (keeping 12 files per schedule by
default), and applies its own SMTP settings, recipients, resource tags,
branding, and entitlement checks. Enabled email schedules require enabled, valid
SMTP settings and at least one recipient in **Alerts → Notifications**. Saving
an enabled email schedule without ready email settings is rejected with HTTP 400
(`email_not_ready`), and running an email schedule checks SMTP before generating
or saving a file so a missing email configuration fails the run rather than
falling back to disk. Transient SMTP errors retry automatically up to 3 attempts
(after 1 minute, then 5 minutes), while uncertain mail-server acceptance is
recorded as `unconfirmed` so you can check the recipient before retrying.
File-backed email reports enforce a 15 MiB attachment limit (disable attachment
to email a saved-path notice instead). The Pulse Account portal may show whether
a workspace has an enabled report schedule, but it does not render cross-client
reports or collect report data in the provider control plane.

## Licensing

MSP and Enterprise capabilities (`multi_tenant`, `unlimited`, and `white_label`, with `white_label` also included on self-hosted Business licences)
are carried on the licence key. MSP plans are sized by client workspace count
(Solo 3, Starter 5, Growth 15, Scale 40); workspace creation is blocked, not
billed, when the limit is reached. The 60-day, two-workspace evaluation and
every paid plan are self-service: you evaluate on your own host and buy from
**Plan** in your provider portal, with nobody to contact.

### Evaluating without a licence

Self-service evaluation is available from the signed provider bundle published
with Pulse v6.10.0. Use this exact release asset and its integrity sidecars. Do
**not** download the moving `main` branch archive or run its `setup.sh` as
root. For a later release, first confirm its release page contains the
versioned provider archive, checksum, and SSH signature before changing the
version below.

Download the versioned asset, verify it with Pulse's pinned release key, and
only then extract and run the guided setup. The commands are chained, so a
failed download, signature or checksum stops before anything is extracted or
run as root:

```bash
export PULSE_VERSION=v6.10.0
export PULSE_MSP_BUNDLE="pulse-provider-msp-${PULSE_VERSION}.tar.gz"
export PULSE_RELEASE_BASE="https://github.com/rcourtman/Pulse/releases/download/${PULSE_VERSION}"

curl -fsSLO "${PULSE_RELEASE_BASE}/${PULSE_MSP_BUNDLE}" &&
curl -fsSLO "${PULSE_RELEASE_BASE}/${PULSE_MSP_BUNDLE}.sha256" &&
curl -fsSLO "${PULSE_RELEASE_BASE}/${PULSE_MSP_BUNDLE}.sshsig" &&
ssh-keygen -Y verify \
  -f <(printf '%s\n' 'pulse-installer namespaces="pulse-install" ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIMZd/DaH+BldzOkq1A8KVTcFk73nAyrE8aJOyf7i00jm pulse-installer') \
  -I pulse-installer \
  -n pulse-install \
  -s "${PULSE_MSP_BUNDLE}.sshsig" < "${PULSE_MSP_BUNDLE}" &&
sha256sum -c "${PULSE_MSP_BUNDLE}.sha256" &&
tar -xzf "${PULSE_MSP_BUNDLE}" &&
cd "pulse-provider-msp-${PULSE_VERSION}" &&
sudo -E bash ./setup.sh
```

The licence request omits an email address unless you export
`PULSE_PROVIDER_MSP_EVAL_EMAIL` before running `setup.sh`, in which case that
address is included in the request.

The host needs Ubuntu 24.04 or similar and ports 80 and 443 free; 2 vCPU,
4 GB RAM and 40 GB of disk is enough for an evaluation. A domain is optional.
Install `curl`, `openssh-client`, `coreutils`, and `tar` before the
verification step. With your own domain, point two DNS records at the host's
public IP: the domain you choose for `DOMAIN` (the portal, at `https://DOMAIN/portal`) and
`*.DOMAIN` (each client workspace, at `https://<client-id>.DOMAIN`). On
Cloudflare, set both to DNS only. The wildcard certificate is issued over
DNS-01 with Cloudflare as the default provider (`CF_DNS_API_TOKEN`, a token
with Zone / Zone / Read and Zone / DNS / Edit on that zone); any other
Traefik dnsChallenge provider works by setting `ACME_DNS_PROVIDER` in `.env`
and putting that provider's credential variables in `dns-credentials.env`.

**Just trying it, with no domain or token?** On a server with a public IP,
press Enter at setup's domain prompt for a trial address. Setup builds an address from the server's IP, in the form
`pulse.<ip-with-dashes>.sslip.io`, and each client gets its own
Let's Encrypt certificate over port 80. You need no DNS records, Cloudflare
account or token, but inbound TCP ports 80 and 443 must be open in your cloud
provider's firewall.

A trial address is for evaluation only:

- Moving to your own domain later means reinstalling every agent, because each
  agent keeps the address it was installed with.
- It stops working if the server's IP changes.
- sslip.io and nip.io are third-party services, and all their users share one
  Let's Encrypt limit on new certificates. When it is used up, setup tries again
  and then tries the other service. Later, **Open client** shows a waiting page
  that keeps trying instead of a browser error.

**Own a domain but have no DNS API token?** Enter the domain and press Enter
at the token prompt. Point the same two A records here, keep ports 80 and 443 open,
and each client gets its own certificate. Nothing needs reinstalling later. Let's
Encrypt allows 50 new certificates a week per registered domain; use DNS-01 if
you will add clients faster than that, or would rather not list each client
address in public certificate logs.

To use a DNS provider other than Cloudflare, copy `.env.example` to
`/opt/pulse-provider-msp/.env` and fill it in before running `setup.sh`.

Setup asks for the domain, an email for certificate notices and, for your own
domain, the Cloudflare token before it installs anything. It ends with
`Pulse Provider MSP is running.`, says whether the certificate was issued and
what to fix if not, and prints the bootstrap command for your portal sign-in
link; run that command with `sudo` as well. In the portal, **Add client** and
then **Install agents** walk the first client to live data.

Leave `CP_PROVIDER_MSP_LICENSE_FILE` blank and `setup.sh` self-issues a
2-client evaluation licence. The bundle sends the public half of the
signing key generated on your host, a setup-stage marker, and a signup-source
label, plus the optional email address. This licence-request payload does not
include the private key, client inventory or credentials; this is not a claim
that setup makes no other network requests. You can then onboard
two real clients and confirm the isolation boundary on your own infrastructure
before buying.

For new signed self-hosted evaluations, `setup.sh` also offers an optional
opt-in prompt (off by default, `CP_MSP_ONBOARDING_TELEMETRY=false` in `.env`,
or set `PULSE_PROVIDER_MSP_ONBOARDING_TELEMETRY=true` before running `setup.sh`)
to share onboarding milestones with Pulse for up to 30 days: a random evaluation
receipt, workspace creation, first accepted agent data within 30 minutes or
later, enabled alert delivery, report generation, and monitoring after seven
days. No client names, inventory, report contents, or licence identifiers are
sent with these counts. Leave it off in labs. To stop it at any time, set
`CP_MSP_ONBOARDING_TELEMETRY=false` and recreate the control plane.

The evaluation licence lasts 60 days and re-running `setup.sh` reuses the one
already on disk. On an air-gapped host set
`PULSE_PROVIDER_MSP_SKIP_EVAL_LICENSE=1`; the portal, provisioning and client
isolation all still work, but client workspaces will not carry MSP capabilities
until a licence is installed, because release-build client runtimes only trust
entitlement leases chained to a Pulse-signed licence.

Client workspaces renew a one-day lease from the control plane. A client that
cannot renew loses its MSP capabilities and falls back to Community behaviour until
it can, so core monitoring keeps running. Renewal stays on the deployment's Docker
network, so `DOMAIN` can point at a private address. Client runtimes from v6.7.0 or
earlier renew over the host's own network and lock instead of falling back: for
them `DOMAIN` must be a public address that containers on this host can reach.
`upgrade.sh --rollout-tenants` moves them on.

`setup.sh` also resolves the four image pins from their published tags when
you leave them blank, writing the resolved digests back into `.env`. The
images are public, so this needs no credentials.

### Buying and renewing

When you need a third client, open **Plan** in the provider portal, pick a
plan and pay through Stripe checkout. When you return to the portal, your
control plane fetches its paid licence from the licence server and restarts
itself to apply it, usually within a minute, so there is no key or file to
copy. If Plan says the purchase could not be confirmed yet, wait a minute and
use **Apply my purchase now**. **Manage billing** in the same place changes
plan (a bigger plan applies at once; a smaller plan, or a move from annual to
monthly billing, applies at renewal), updates your card, shows invoices, and
cancels renewal. The control plane refreshes its licence every 6 hours, so
it renews itself for as long as the subscription does.

A paid licence stays valid for 14 days past the end of the paid period, so a
late card payment does not interrupt anything. When a paid licence or an
evaluation expires, a further 7-day grace period follows, and then the
licence lapses. The control plane and portal keep
running so you can buy or renew from Plan, core monitoring keeps running in
every client workspace, the client workspaces lose their MSP capabilities, and
no new clients can be added until a current licence is in place again.
`provider-msp status` reports `license_lapsed=true`.

### How the licence binds your platform

In the provider-hosted model the licence is a signed file that also binds
your control plane's entitlement lease signing key:

1. `setup.sh` generates `CP_ENTITLEMENT_SIGNING_PRIVATE_KEY` locally; the
   private key never leaves your host.
2. The evaluation licence, and every licence bought from Plan, binds the
   public half of that key, which setup and the portal send for you.
3. The control plane refuses to start in provider mode if the licence and
   key do not match, so a misconfigured stack fails at startup instead of
   provisioning client workspaces that silently run unlicensed.

Scale, at 40 client workspaces, is the largest plan across both
provider-hosted MSP and Pulse Cloud hosted MSP, with no larger MSP plan today.

Each client gets its own Docker network, and Docker's default address ranges run
out at about 30 networks on a host. Before you pass 25 clients, give Docker more:
add this to `/etc/docker/daemon.json`, using a range your network does not use,
then restart Docker. Containers stop while it restarts.

```json
{ "default-address-pools": [{ "base": "10.200.0.0/16", "size": 24 }] }
```

Client runtimes lease their entitlements from your control plane (the
control plane injects the refresh endpoint; nothing phones Pulse Cloud) and
verify each lease through the licence chain: Pulse's embedded key signs your
licence, your licence binds your signing key, your signing key signs the
lease. Leases carry the MSP capability set plus `white_label`, so branded
per-client reports work inside every client workspace. When the licence
lapses, leases stop verifying and client runtimes fall back to Community
behavior; renewing from Plan restores them without any change on the host.

## Upgrading to a new release

Download and verify the new release's provider bundle exactly as for a fresh
install (set `PULSE_VERSION` to the new release), then run its `upgrade.sh`
from the extracted bundle directory:

```bash
cd "pulse-provider-msp-${PULSE_VERSION}"
sudo -E bash ./upgrade.sh --dry-run   # pulls the new images and shows the plan; changes no service or setting
sudo -E bash ./upgrade.sh             # moves the control plane and ingress to this release
sudo -E bash ./upgrade.sh --rollout-tenants   # also moves every client runtime onto it
```

`upgrade.sh` works on your existing install (`/opt/pulse-provider-msp` unless
you set `PULSE_PROVIDER_MSP_INSTALL_DIR`). It checks the platform and takes a
verified backup before changing anything, then keeps a copy of `.env`
(`.env.pre-upgrade-<time>`), installs the bundle's files, pins the control
plane and client runtime images to the new release, and starts them. Pass
`--keep-image-pins` if you pin images by hand. Run from the install directory
instead, `upgrade.sh` re-applies the image pins already in `.env`.

Without `--rollout-tenants`, client runtimes keep running their current
release; only their configured image changes. Run it with
`--rollout-tenants` when you are ready to move every client, which replaces
each runtime in turn and waits for it to report healthy.

A client that does not become healthy goes back to its previous runtime and to its
data from just before the change, and the next client is tried. The command then
ends with an error. New clients would still get the new release, so put back the
`CP_PULSE_IMAGE` line from `.env.pre-upgrade-<time>` and run
`sudo docker compose up -d control-plane`.

Upgrading from v6.4.x: a v6.4.x control plane can stop client runtimes, a bug
fixed in v6.5.0, and it stops them again while it runs. If the dry run stops
with `unhealthy active workspaces` and
`sudo docker ps -a --filter 'name=^pulse-t-[A-Z0-9]+$'` lists client runtimes
as `Exited`, stop the old control plane and start only those current runtimes
(the pattern leaves out the `.pre-<run>` copies an earlier rollout kept), wait
about a minute for them to report healthy, then run the dry run again from
the extracted bundle directory:

```bash
(cd /opt/pulse-provider-msp && sudo docker compose stop control-plane)
sudo docker start $(sudo docker ps -aq --filter 'name=^pulse-t-[A-Z0-9]+$')
sudo -E bash ./upgrade.sh --dry-run   # still from pulse-provider-msp-${PULSE_VERSION}
```

## Backups and moving to a new host

`upgrade.sh` takes a verified backup before it changes anything. To take one
yourself, from the install directory:

```bash
cd /opt/pulse-provider-msp
sudo docker compose run --rm control-plane provider-msp backup create
```

A backup holds the control plane's data, every client's data and your licence.
It does not hold `.env` or `dns-credentials.env`. Keep your own copy of both,
readable only by you, because `.env` holds the signing key your licence is bound
to (see [How the licence binds your platform](#how-the-licence-binds-your-platform)).
With a different key, the control plane refuses that licence and won't start.
Backups are written to the same host, under `backups/provider-msp` in the data
directory, so copy them to another machine too.

To check a restore without changing anything:

```bash
sudo docker compose run --rm control-plane provider-msp backup verify \
  /data/backups/provider-msp/provider-msp-backup-YYYYMMDDTHHMMSSZ.tar.gz
sudo docker compose run --rm control-plane provider-msp backup restore \
  /data/backups/provider-msp/provider-msp-backup-YYYYMMDDTHHMMSSZ.tar.gz \
  --target-data-dir /data-restore-drill \
  --dry-run
```

A full move to a new host has no tested procedure yet, so keep the old host
running until the new one works.
