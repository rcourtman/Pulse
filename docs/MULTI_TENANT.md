# Multi-Tenant Organizations (Enterprise/Internal)

Pulse supports shared-process organizations for Enterprise and internal multi-organization deployments. Each organization gets its own infrastructure, resources, alerts, and audit log namespace on the same Pulse process.

This is not the canonical Pulse MSP model for separate customer businesses. MSP crosses legal and security ownership boundaries, so the canonical MSP route is provider-hosted: a Stripe-free provider control plane runs one isolated Pulse runtime per client workspace. Use shared-process organizations when one owner is deliberately separating internal sites, teams, departments, or environments.

## Requirements

| Requirement | Detail |
|---|---|
| **Feature flag** | `PULSE_MULTI_TENANT_ENABLED=true` |
| **License** | Enterprise license with `multi_tenant` capability |

Without these, all API calls return `501 Not Implemented` (flag off) or `402 Payment Required` (no license). The **default** organization always works regardless.

The Community, Relay, Pro, and Business tiers do not include the `multi_tenant` capability, and Enterprise licensing is not sold self-serve on the pricing page. Email [support@pulserelay.pro](mailto:support@pulserelay.pro) to arrange an Enterprise license.

## Quick Start

1. Set `PULSE_MULTI_TENANT_ENABLED=true` through your [deployment configuration](#applying-the-feature-flag).
2. Activate your Enterprise license in **Settings → System → Plans & Billing**.
3. Create the organization in **Settings → Organization → Overview** (see [Creating an Organization](#creating-an-organization)).
4. Assign infrastructure to the organization.
5. Use the **Org Switcher** in the header bar to switch between organizations.

## Concepts

### Organizations

An organization is a separate monitoring namespace inside the same Pulse runtime:

- Its own set of monitored nodes and resources.
- Its own alerts, thresholds, and notifications.
- Its own audit log.
- Its own configuration directory on disk.

The **default** organization always exists and is used when multi-tenant is disabled. It cannot be deleted or renamed.

### Roles

Each member has a role within an organization:

| Role | Permissions |
|---|---|
| **Owner** | Full control. Can transfer ownership, delete the org. |
| **Admin** | Manage members, shares, and org settings. Can delete the org. Cannot transfer ownership. |
| **Editor** | Read/write access to org resources. Cannot manage members or shares. |
| **Viewer** | Read-only access to all org data. |

### Resource Sharing

Organizations can share specific resources with other organizations:

- Share a VM, container, machine agent, storage, PBS, or PMG resource with another org.
- Assign an access role (`viewer`, `editor`, or `admin`) to the share.
- The receiving org must accept the share before it sees the resource alongside its own.

## Before Using the API

Create and delete organizations, and manage members and shares, in the signed-in Pulse UI.
These changes require **session-based user authentication** and the relevant
organization role; API tokens are rejected with `403 session_required`, even
when they have `settings:write`. The UI handles the session and CSRF protection.
Do not extract a session cookie or CSRF token into a shell command.

The read-only examples use an org-bound token with `settings:read`. Define the
`pulse_api` helper and prepare its private header file from
[API authentication](API.md#-authentication) in the same Bash session. This is
local example code, not an installed Pulse command.
Keep the token out of command lines, URLs and reports. A token's organization
binding is an access boundary: changing a URL or `X-Pulse-Org-ID` header does
not grant it access to another organization.

The helper requires curl 7.76 or later, ignores local trace/verbose defaults,
and applies a five-second connection limit and twenty-second whole-request
limit. It does not follow redirects or retry. It prints only the HTTP status
and the path to a new owner-only file containing the response, including on
HTTP failure. Member identities, resource details and error bodies stay out of
terminal output; open the file privately and share only a relevant redacted
excerpt, not whole member, share or infrastructure responses. A partial file
after a transport failure is not a complete list or proof that no members or
shares exist. HTTP 401/402/403 and redirects are not successful reads; do not
widen a token or use a session cookie to bypass them.

The helper's loopback origin applies on the Pulse host; remotely, follow its
HTTPS instructions and keep certificate verification enabled. Replace the
example organization ID `production-datacenter` with your own, and run each
read separately. The helper's support for other HTTP methods does not make
organization mutations token-authenticated; keep member and share changes in the
signed-in UI with its session and CSRF protection.

## Managing Organizations

### Creating an Organization

**UI:** Settings → Organization → Overview → **Create organization**. Enter a
name. Pulse suggests an ID from it, which you can change before creating but not
later. The new organization appears in the Org Switcher at once, and Pulse
offers to switch to it. Only instance administrators see the button. Hosted
workspaces have no create or delete control.

**API contract:** `POST /api/orgs`, session authentication only:
```json
{"id": "production-datacenter", "displayName": "Production Datacenter"}
```

The creator becomes the owner. A user who is not an instance administrator
can own at most 20 organizations: past that, creating one, or being handed one
by another such user, returns `409` with `organization_limit_reached`.
`id` is a stable ID of 1–64 characters using
letters, digits, periods, underscores or hyphens, but not `.` or `..`. Use a
simple lowercase/hyphen ID such as the example. `displayName` is the name
shown in Pulse. `name` and `description` are not the creation fields.

### Deleting an Organization

**UI:** Settings → Organization → Overview → **Delete organization**, as an
owner or admin of that organization. Type its name to confirm. This cannot be
undone: Pulse deletes its monitoring data and history, alerts, settings,
connections, notification destinations, audit log, membership and the resources
it shares. Agents that use its tokens stop reporting. Pulse then selects another
organization you can use.

The `default` organization cannot be deleted. A suspended organization cannot be
opened or deleted until whoever runs the Pulse server lifts the suspension.

**API contract:** `DELETE /api/orgs/{id}`, session authentication only.

Deleting an organization revokes API tokens bound to that organization ID
before removing its data. Creating an organization also clears any stale
credentials left bound to that ID, so old tokens cannot carry over if an ID is
reused.

### Switching Organizations

Use the **Org Switcher** in the header to select an organization. Pulse clears
organization-scoped monitoring and AI state, reconnects the live data stream,
and requests the selected organization's data. This is not a new sign-in, a
transfer of saved infrastructure or a grant of membership.

The list is in name order. Each browser tab keeps its own selection, so two
tabs can show two organizations. A new tab opens on the last one selected.

Before switching, finish or deliberately discard any unsaved edit. Pulse asks
first when a switch would lose edits in Settings or Alerts. If a change
is still being saved, or its result is uncertain, keep the selection unchanged
and follow [unconfirmed changes](#a-settings-change-could-not-be-confirmed).
Drafts must not be carried into a different organization.

Check the header selection and, once loaded, the organization ID in
**Settings → Organization → Overview** before editing. Display names can be
similar; use the stable ID to distinguish them. The **Organization switched**
message is not confirmation that the selected organization’s data loaded or
that the current user can edit it. Follow [switch recovery](#organization-data-not-loading-after-switch)
if the data or controls are unavailable.

### Managing Members

**UI:** Settings → Organization → Access

**Read-only API:**
```bash
pulse_api GET /api/orgs/production-datacenter/members
```

**Invite or update a member:** use the Access panel as an owner or admin.
Its API contract is `POST /api/orgs/{id}/members`, session authentication only:
```json
{"userId": "user-id", "role": "editor"}
```

For a new member, the response is `202` with a pending invitation; the user
must accept it in Pulse before gaining access. Someone with no organization yet
sees the invitation after signing in. Someone who already uses another one finds
it in **Settings → Organization → Access**. Pulse sends no message about it, so
tell them. An existing member's role is
updated by posting their `userId` and new role to the same endpoint, not by
PATCHing a member URL:
```json
{"userId": "user-id", "role": "admin"}
```

Only the current owner can transfer ownership, and only to an existing member
after fresh sign-in. The owner cannot be demoted or removed as an ordinary
member update.

**Default-organization membership:** In self-hosted shared-process
multi-organization mode, accessing the `default` organization requires either
instance administrator authority or explicit membership in `default`. Instance
administrators manage `default` members in **Settings → Organization → Access**
(or via session-authenticated `POST /api/orgs/default/members` and
`DELETE /api/orgs/default/members/{userId}`). Adding a member to `default` takes
effect immediately with HTTP `200` (not as a pending invitation) and assigns
only the `viewer` organization role, because instance RBAC roles control what
that user can do. Requesting any other organization role for `default` returns
HTTP `400` (`invalid_role`).

On first startup under this policy, Pulse runs a one-time migration recorded in
`default-org-access-migration.json` in the base data directory. Existing RBAC
users who belong to no other organization and have no pending invitation are
added as `viewer` members of `default` (`migration:default-org-access`).
Proxy-authenticated users have no stored RBAC assignment to migrate from and
must be added explicitly by an instance administrator.

Removing a member from any organization (including `default`) revokes their
access immediately. For a non-default organization, removing a member also
immediately blocks user-owned API tokens bound to that organization, while
machine and agent credentials stay with the organization until revoked or the
organization is deleted. Active WebSocket and SSE streams re-check organization
access every 10 seconds, closing streams after membership removal,
default-organization revocation, or loss of instance-administrator authority.

### Sharing Resources

**UI:** Settings → Organization → Sharing

Create the share as an owner or admin of the source organization. An owner or
admin of the target organization then accepts it in **Sharing → Incoming**.
Until acceptance, the share is pending and does not grant access.

**API contract:** `POST /api/orgs/{id}/shares`, session authentication only:
```json
{
  "targetOrgId": "other-org-id",
  "resourceType": "vm",
  "resourceId": "vm:101",
  "accessRole": "viewer"
}
```

Use `accessRole`, not `role`, and the resource type and ID returned by Pulse,
not a display name. Supported types include `vm`, `system-container`, `agent`,
`node`, `docker-host`, `storage`, `pbs` and `pmg`; the generic types `host` and
`container` are not supported. Changing a share's access role makes it pending
again, so the target must accept the new grant.

**Read-only incoming shares:**
```bash
pulse_api GET /api/orgs/production-datacenter/shares/incoming
```

## Monitoring Multiple Internal Estates

An Enterprise deployment can run one central Pulse server and keep each internal estate in its own organization, so dashboards, alerts, notifications, and audit logs are scoped by organization. The same default node names (`pve`, `pve1`) in different organizations do not collide, because each organization is a separate namespace.

Use this for one company operating many internal sites, teams, departments, or environments. Do not use this as the default MSP model for unrelated customer businesses; MSP client isolation belongs to the provider-hosted client-workspace model with one isolated Pulse runtime per client.

To onboard an internal estate:

1. **Create an organization for the estate** (see [Creating an Organization](#creating-an-organization)).
2. **Create org-bound API tokens with the reporting scope each agent path requires**, bound to that estate's organization (`orgId`): `agent:report` for unified/host/Proxmox agents (`/api/agents/agent/report`), `docker:report` for Docker agents (`/api/agents/docker/report`), and `kubernetes:report` for Kubernetes agents (`/api/agents/kubernetes/report`). Prefer separate scoped tokens per agent role. A token bound to a single organization automatically routes every agent that uses it into that organization, with no extra header required. Binding also scopes the token: an org-bound token cannot access other organizations, including the default org (bind `default` explicitly if a token genuinely needs it). Legacy unbound tokens keep their default-org access.
3. **Install the estate's agents** (Proxmox host, Docker, Kubernetes) using the matching scoped token for each agent type. Their telemetry lands in the selected organization.
4. **(Optional) Alias node names per estate.** If two estates both use the default `pve` hostname and you want them visually distinct, set `--hostname` (or the `PULSE_HOSTNAME` environment variable) on the agent, for example `--hostname "acme-pve1"`. See [UNIFIED_AGENT.md](UNIFIED_AGENT.md).
5. **(Optional) Isolate the agent control plane on its own port.** When remote nodes reach the central server across the internet, enable [Split-Port Agent Ingest](CONFIGURATION.md#split-port-agent-ingest-network-isolation) so reports and command WebSockets share a dedicated, firewalled agent port that never exposes the web UI or management API.

**Addresses an organization admin can use.** Organization owners and admins can add their organization's infrastructure connections, availability checks and SMTP server, but cannot point them at the Pulse server's own loopback, link-local or cloud metadata and credential endpoints (`169.254.169.0/24`, `169.254.170.0/24`, AWS `fd00:ec2::/64`, GCP `fd20:ce::254`, Alibaba `100.100.100.200`, Oracle `192.0.0.192`, Azure `168.63.129.16`, `metadata.google.internal`, `metadata.goog`). Private network addresses work in self-hosted organizations. An organization's TrueNAS and vCenter connections and availability checks follow these limits each time they connect, and connect without a web proxy. Save an availability check from v6.11 or earlier once to apply this. Proxmox connections and the SMTP server follow the limits in the same way once an organization owner or admin adds them, changes their address or imports them from a backup. The same applies to a connection that a setup script or agent registers for the organization, and to one that stops connecting through an agent. Pulse does not read temperatures over SSH for connections under these limits, so install the Pulse agent on those hosts to see temperatures. Connections saved before that keep working as they do now. If Proxmox reports a cluster member on an address the organization cannot use, Pulse shows that member as unavailable and keeps monitoring the others. An instance administrator can lift the limits for one connection by saving it with its address. For self-hosted same-host SSO providers reachable only over loopback or a link-local host gateway, `PULSE_SSO_TRUSTED_ORIGINS` can opt in exact `https://` origins while keeping TLS verification, same-origin redirects, and the unconditional cloud metadata block in place. On hosted Pulse Cloud, direct connections, availability checks, address probes and SMTP targets also refuse private networks and shared/special-use internal ranges (`100.64.0.0/10` such as carrier-grade NAT or Tailscale overlays, `192.0.0.0/24`, `198.18.0.0/15`, and `240.0.0.0/4`), and `PULSE_SSO_TRUSTED_ORIGINS` is ignored, so use outbound Pulse agents for private or overlay-network infrastructure and public endpoints for SSO. Saving or testing new Apprise command-line targets in **Alerts → Notifications** also requires an instance administrator (organization owners and admins configure Apprise through an HTTP API server instead). An instance administrator can add infrastructure connections, availability checks, and SMTP targets without those tenant-only restrictions, while alert webhooks, Apprise HTTP endpoints, audit webhooks, Cloud Companion off-site webhooks, and SSO fetches still enforce the shared cloud metadata and platform credential floor ahead of **Allowed Private IP Ranges for Webhooks** and `PULSE_SSO_TRUSTED_ORIGINS` (including trailing-dot hostnames, DNS answers, and IPv6 transition forms). External watchdog (dead-man switch) ping URLs (`/api/alerts/deadman`) follow the same split: non-instance organization administrators receive HTTP `403` without saving when the target violates tenant outbound policy (including private and shared/special-use networks on Pulse Cloud, while self-hosted LAN watchdogs and instance administrators keep working), and every deployment refuses cloud metadata, credential, and same-host targets (including IPv6 transition forms) at both save and dial time. AI `fetch_url` enforces that same unconditional cloud metadata floor ahead of `PULSE_AI_ALLOW_LOOPBACK` and `PULSE_AI_ALLOW_PRIVATE_IPS` with pre-connect pinned-IP dialing. A configuration backup that an organization admin imports (`POST /api/config/import`) is held to the same outbound and Apprise command-line rules across Proxmox connections, SMTP servers, and External watchdog (`deadMan.pingUrl`) ping URLs: Pulse refuses the whole backup with HTTP `403` (`Backup not imported.`) before staging anything, and an instance administrator can import it instead. When a PVE or PBS connection is bound to an outbound proxy agent (`proxyAgentId`), node updates and connection tests route through that organization's connected agent over `/api/agent/proxmox-proxy/ws` rather than dialing from the Pulse server, so the server-side outbound destination block does not reject private or NATted addresses on that proxied node record (explicit cluster endpoint IP overrides are still checked).

Route each estate's alerts into the right internal system with per-organization webhooks or the org-scoped alerts API. Notification destination endpoints (`/api/notifications/*`) refuse API tokens bound to a non-default organization with HTTP `403`, and instance-wide (unbound or `default`-bound) API tokens are denied access to non-default organizations (`403 access_denied`), so manage non-default organizations' webhooks, email, and Apprise in a signed-in organization owner or admin session (instance-wide `settings:read` and `settings:write` tokens work only for the `default` organization). By contrast, `/api/alerts/*` accepts organization-bound `monitoring:read` and `monitoring:write` tokens. See the multi-tenant section of [WEBHOOKS.md](WEBHOOKS.md).

**Licensing:** self-hosted multi-tenant requires an Enterprise license with the `multi_tenant` capability (see [Requirements](#requirements)). MSP licensing is separate and is based on a signed provider MSP license that sets the client workspace cap for isolated client runtimes, not shared-process organizations.

## Settings Panels

When multi-tenant is enabled, **Settings → Organization** shows:

| Panel | Description |
|---|---|
| **Overview** | Organization display name (editable), org ID, creation date, member count, create and delete organization |
| **Access** | Member list, invite/remove members, change roles |
| **Sharing** | Outgoing and incoming resource shares |
| **Billing** | Organization plan, usage policies and subscription status (the "Billing & Usage" panel). Instance administrators see it while the default organization is selected |

**Org-scoped General Settings, branding, and hosted Portal navigation:** For
organization-scoped sessions without instance-admin system-settings access
(`settingsCapabilities.systemSettingsRead` is `false` on `/api/security/status`),
**Settings → System → General** hides instance-admin mutation cards (usage data
and privacy, Docker/Podman update checks, and guest Docker discovery), shows
monitoring cadence in read-only mode, hydrates existing branding from
`GET /api/runtime/branding`, and saves white-label branding through
`PUT /api/runtime/branding` (requiring the `white_label` entitlement) rather
than `/api/system/settings/update`. `/api/security/status` also reports
`settingsCapabilities.discoveryRead` (host LAN `/api/discover`, instance admin +
`settings:write`) and `settingsCapabilities.actionApprove` (`/api/ai/approvals`
and `/api/actions/pending`) so org-scoped and non-approver sessions do not poll
routes they cannot access. It also reports
`settingsCapabilities.alertPolicyWrite` (`PUT /api/alerts/config`,
**Thresholds** and **Schedule** tabs, **Send notifications**, **Turn on
delivery**, and **Clear All History**) so non-admin RBAC alert operators can
edit alert policies without reading `/api/notifications/*`. In hosted workspaces,
`/api/license/runtime-capabilities` includes `cloud_portal_url` so the
application header renders a **Portal** link back to the hosted Pulse Account
portal.

## API Reference

| Method | Endpoint | Description |
|---|---|---|
| `GET` | `/api/orgs` | List organizations the current user can access |
| `POST` | `/api/orgs` | Create a new organization (session only) |
| `GET` | `/api/orgs/{id}` | Get organization details |
| `PUT` | `/api/orgs/{id}` | Update organization (session only) |
| `DELETE` | `/api/orgs/{id}` | Delete organization (session only) |
| `GET` | `/api/orgs/{id}/members` | List members |
| `POST` | `/api/orgs/{id}/members` | Invite a member, update an existing member's role, or grant `default` viewer access as an instance admin (session only) |
| `DELETE` | `/api/orgs/{id}/members/{userId}` | Remove a member (session only) |
| `GET` | `/api/orgs/{id}/invitations` | List pending invitations for an organization (session only) |
| `DELETE` | `/api/orgs/{id}/invitations/{userId}` | Revoke a pending invitation (session only) |
| `GET` | `/api/org-invitations` | List the current user's pending invitations (session only) |
| `POST` | `/api/org-invitations/{id}/accept` | Accept your pending invitation (session only) |
| `DELETE` | `/api/org-invitations/{id}` | Decline your pending invitation (session only) |
| `GET` | `/api/orgs/{id}/shares` | List outgoing shares |
| `GET` | `/api/orgs/{id}/shares/incoming` | List incoming shares |
| `POST` | `/api/orgs/{id}/shares` | Create or update a share (session only) |
| `POST` | `/api/orgs/{id}/shares/incoming/{shareId}/accept` | Accept an incoming share (session only) |
| `DELETE` | `/api/orgs/{id}/shares/incoming/{shareId}` | Decline an incoming share (session only) |
| `DELETE` | `/api/orgs/{id}/shares/{shareId}` | Remove a share (session only) |

### Tenant Context

All data-fetching endpoints respect the active organization context. Selection is checked in this order before authorization runs:

1. `X-Pulse-Org-ID` header (explicit request selection)
2. `pulse_org_id` browser cookie (separate from the sign-in session cookie)
3. Single-organization-bound API token (`orgId` or a single-entry `orgIds` list) when neither the header nor `pulse_org_id` is sent. Tokens bound to multiple organizations still require an explicit `X-Pulse-Org-ID` header.
4. Signed-in user's landing organization when no header, `pulse_org_id` cookie, or API token is present: their workspace in a hosted runtime, or the first organization they belong to when shared-process multi-organization mode restricts `default`.
5. Falls back to the `default` organization.

Neither the active context nor a token scope overrides organization membership
or a token's organization binding. A request without an explicit API token does
not resolve or start a cold non-default organization monitor merely by sending
`X-Pulse-Org-ID` or a session cookie.

AI settings and AI request handlers (`AISettingsHandler` and `AIHandler`) also
fail closed for non-default organizations. When multi-tenant monitor or
persistence managers are unavailable (for example during startup or reload),
Pulse never falls back to the `default` organization's read state, unified
resource provider, configuration, persistence, or AI service.

When a signed-in user without an API token targets `default` without instance
administrator authority or explicit `default` membership, Pulse returns HTTP
`403` with error code `default_org_access_denied`. Organization-neutral
bootstrap routes (`/api/security/status`, `/api/logout`, `/api/health`,
`GET /api/orgs`, `/api/org-invitations`, `/api/org-invitations/*`, and the app
shell and static assets, excluding `/ws`, `/simple-stats`, and `/debug`) remain
accessible even with a stale `default` selection so the user can load the UI,
list their organizations, accept invitations, and sign out.

## Storage

- The **default** org uses the root data directory (backward compatible).
- Non-default orgs store data in `{data-dir}/orgs/{org-id}/`.
- Organization metadata is stored in `org.json` inside each org directory.
- `default-org-access-migration.json` in the base data directory records the one-time default-organization viewer migration so it does not re-run.
- When multi-tenant is first enabled, legacy single-tenant data is migrated into `orgs/default/` with symlinks for compatibility.

## Troubleshooting

### "Multi-tenant functionality is not enabled. Set PULSE_MULTI_TENANT_ENABLED=true to enable." (501)

Apply the flag in your [deployment configuration](#applying-the-feature-flag).

### "Multi-tenant access requires an Enterprise license" (402)

Activate an Enterprise license with the `multi_tenant` capability in **Settings → System → Plans & Billing**.

### Organization data not loading after switch

1. **Keep the working administrator session.** Check the header selection
   against the intended organization, then the stable ID in **Overview** when
   it loads. If the intended organization is missing from the switcher, an
   existing owner or admin can check saved membership in their own session.
   Do not switch to another organization or grant a wider role just to make a
   failed request pass. Instance roles and organization membership are separate;
   see [RBAC setup and recovery](RBAC.md#quick-start).
2. **Distinguish unread from empty.** An unavailable panel is not proof that saved
   infrastructure, members or shares were removed. In the affected Organization
   panel, use its read-only recovery control:
   - **Reload organization** reads saved organization details.
   - **Reload access** reads saved members and invitations.
   - **Reload sharing** reads saved incoming and outgoing shares.

   Check that the panel identifies the intended organization and finishes
   loading successfully before making changes. These controls do not repeat
   a rename, invitation, role change or sharing change.
3. **Do not rebuild missing-looking state.** If Pulse reports **Failed to load
   organizations. Using default.**, the fallback selection is not evidence that
   another organization's data moved to Default. Do not recreate infrastructure
   there, delete saved configuration or clear browser storage to diagnose it.
   A refused read (401/403) is not an empty list; keep the intended account and
   scope rather than substituting a broader token or changing access rules.

A hard refresh cannot restore membership or prove that a save failed, and it
can discard an unsaved draft. Do not sign out of the working administrator
session, restart Pulse or reinstall agents as a first response to this error.

If an organization you had open was deleted or suspended, or you were removed
from it, reloading the page opens an organization you can still use. If there
is none, Pulse says so and lists any invitations.

#### A settings change could not be confirmed

A failed response does not prove that a write failed. Keep the same
organization; do not start a competing change while one is still in progress.
Once it has settled, use the relevant **Reload** control above to inspect saved
state before deciding whether another change is needed. Do not resend an
invitation, repeat a rename or role/share change, or replay it after switching
accounts or organizations. If the saved result still cannot be read, leave
further changes alone rather than guessing or overwriting it.

For an unresolved failure, record the Pulse version, affected panel, time,
organization ID or consistent private alias, and the visible error. Review any
existing logs privately and share only a relevant redacted excerpt. Keep member
identities, resource inventories, tokens, cookies, HAR files and **Copy as cURL**
output private; do not enable Debug logging or weaken HTTPS or scoped access
just to collect a report.

### An alert link opens the wrong organization

Links in alert messages do not name the organization that sent them, so they
open in the organization selected in that browser. Select the right one in the
Org Switcher. The link's alert then opens.

### Shared resources not appearing

1. Verify the share exists and has been accepted: **Settings → Organization → Sharing → Incoming**.
2. Confirm the share role grants sufficient access.
3. Check that the source org's resources are online.

## See Also

- [Plans & Entitlements](PULSE_PRO.md), multi-tenant availability by plan
- [Pulse Cloud](CLOUD.md), hosted Pulse environment
- [Security](../SECURITY.md), authentication and authorization model

## Applying the feature flag

Set `PULSE_MULTI_TENANT_ENABLED=true` in your existing deployment's environment
configuration, not only in an interactive shell. Check
[environment precedence](CONFIGURATION.md#common-overrides-environment-variables)
if a managed value overrides the file you edited.

Apply this deliberate setup change in a maintenance window using your
[deployment-specific controls](DEPLOYMENT_MODELS.md#updates-by-model):

- **Docker or Compose:** recreate or redeploy the existing Pulse server with
  the changed environment. Keep the same pinned image, persistent data mount,
  credentials and other settings. A restart alone does not apply a changed
  container environment.
- **systemd:** update the server's existing environment source. Reload systemd
  if its unit or drop-in changed, then restart the actual Pulse server unit,
  not its agents. Do not start a server that was deliberately stopped.
- **Kubernetes:** update the existing workload controller's configuration and
  let its normal rollout apply the environment. Restarting an old pod without
  changing its template does not set the flag.

Pulse monitoring and alerts are unavailable while its server is stopped or
being replaced. Preserve a working administrator recovery path and check the
running instance afterwards. Enabling the flag is not a licence or membership
grant, and a successful restart or rollout alone does not prove organization
access. Keep the Enterprise capability, session authentication and existing
organization permissions intact. Do not reset data, recreate organizations or
re-enrol agents to clear a 501 response.
