# Pulse Plans and Entitlements (Community / Pro / Business / Cloud / MSP)

This document explains Pulse's current plans, self-hosted commercial model, and
how those plans map to runtime feature gates.

## Pulse Mobile and Retired Relay Subscriptions

Pulse Mobile and Relay retire on **31 March 2027**. Existing paired phones keep
working until then. Relay is no longer sold; existing Relay subscribers receive
Pro features at their current price for as long as their subscription continues.
Those Pro features do not end with the app's retirement.

Relay connects the app, not the web UI. To reach Pulse away from home, use your
own VPN or tunnel. For alerts on your phone afterwards, add an ntfy, Gotify or
Pushover destination under **Alerts** and open Pulse in your phone's browser.
See [Relay / Pulse Mobile](RELAY.md) for existing pairing and security details.

## Plan Mapping (User-Facing -> Code Tiers)

Pulse uses capability keys (for example, `ai_autofix`) to gate features at runtime. Those capabilities are bundled into internal tiers in `pkg/licensing/features.go`.

User-facing plans map to internal tiers as follows:
- **Community**: `free`
- **Retired Relay**: `relay` remains a compatibility tier, not a plan to buy. Continuing Relay subscriptions receive Pro entitlements.
- **Pro**: `pro`, `pro_annual`, `lifetime`
- **Business**: `business`, `business_annual` (all Pro capabilities plus `white_label` custom application header and report branding, unlimited team seats, and next-business-day commercial support target)
- **Cloud**: `cloud` for hosted Pro-level instances, with `enterprise` for internal multi-organization add-ons
- **MSP**: `msp_*` plan versions (Solo 3, Starter 5, Growth 15, or Scale 40 client workspaces), available either self-hosted (provider-hosted control plane with a signed MSP license) or managed via **Pulse Cloud hosted MSP** (`https://cloud.pulserelay.pro/cloud/msp/signup`). Both MSP options include `white_label` header and report branding, and Scale is the largest MSP plan today.

Notes:
- `lifetime` keeps the same runtime feature set as Pro, and lifetime plus grandfathered recurring legacy entitlements are not metered by self-hosted monitoring or child-resource volume under the current v6 policy. Other migrated legacy paid installs can still carry cohort continuity metadata for support and audit, but self-hosted monitoring volume is no longer the paid gate.
- `pro_plus` remains a legacy compatibility tier for existing holders. It is not a current public self-hosted plan because monitored-system volume is no longer the paid boundary.
- Items marked **Enterprise*** require an Enterprise/custom entitlement rather than the base hosted or MSP tier.
- If you are self-hosting, you can use capability keys and `GET /api/license/features` to discover exactly what is active in your instance.
- Ordinary self-hosted Pulse stays free-first. MSP and Enterprise paths are explicit commercial paths and should not appear in normal self-hosted monitoring flows.

## Self-Hosted Commercial Model

Pulse does not monetize self-hosted users on monitored-system volume. The counted
unit remains a monitored system for product understanding, migrations, and
inventory truth, but self-hosted core monitoring is not the paid gate.

Self-hosted pricing is:

| Plan | Price | Core monitoring | Metric history | Purpose |
|---|---:|---|---:|---|
| Community | Free | Included | 90 days | Full self-hosted monitoring for normal homelab use |
| Pro | $79/yr or $8.99/mo | Included | 90 days | Larger setups and small teams: Patrol investigation and fixes, centralized agent profiles, scheduled reporting, 3 named seats, RBAC, and signed audit logs |
| Business | $399/yr | Included | 90 days | Company teams: unlimited seats, custom application & PDF report branding, and all Pro features |

Metric history is free on every plan: charts go back as far as storage
retention keeps (90 days by default). Continuing Relay subscribers receive Pro
features at their existing price. On Community installs, **Settings → System →
Plans & Billing** lists both **Pro** and **Business** under **Available plans**:
the **Pro** card leads with **Patrol acts on what it finds**, followed by **For
larger setups** and **For your team**, and each paid card notes before purchase
that Pro or Business features run on the Pulse Pro build and that the **Plan**
tab switches the install in place, or provides the Docker commands or download,
after purchase while keeping your data and settings intact (this note is omitted
on the Pro build or when no build is reported). Workplace Settings tabs (**Data
& Reports**, **Roles**, **Users**, **Audit Log**, **Audit Webhooks**) remain
visible in Settings for discovery without adding prompts to monitoring pages.

Counted examples:
- Proxmox PVE node
- PBS or PMG server
- Standalone Linux, Windows, or macOS host
- Docker host
- TrueNAS or Unraid system
- Kubernetes cluster

Not counted separately:
- VMs
- containers
- pods
- disks
- pools
- datastores
- backup jobs
- other child resources under a counted top-level system

Runtime rules:
- API-backed monitoring and agent-backed monitoring use the same counted-system
  model. Self-hosted public plans include core monitoring without a
  monitored-system volume gate; finite
  capacity policies apply only where a hosted, enterprise, or explicit
  compatibility policy says so.
- If the same system is seen through both paths, it counts once.
- Deduplication follows canonical unified-resource identity rather than transport-specific state.

Migration policy:
- Legacy recurring Pulse Pro subscriptions already active before the public v6 pricing cutover keep their grandfathered recurring price until cancellation. Self-hosted monitoring and child-resource volume are not metered under the current v6 policy.
- Existing lifetime license holders remain valid, with self-hosted monitoring and child-resource volume not metered under the current v6 policy.
- Supported legacy paid v5 migrations outside that recurring grandfathered path can still exchange into the v6 activation model without losing self-hosted monitoring access. Migration metadata can preserve the original cohort for support and audit, but monitored-system volume is no longer the paid gate.

### Paid Customer Continuity Matrix

| Customer cohort | What happens in v6 | Pricing and capacity outcome |
|---|---|---|
| Legacy recurring subscriber from a v5 or earlier Pulse Pro monthly/annual plan, already active before the public v6 pricing cutover | The install can migrate into the v6 activation model without forcing a repurchase. | The existing recurring price stays in place while the subscription remains continuously active; self-hosted monitoring and child-resource volume are not metered under the current v6 policy. |
| Existing lifetime license holder | The license remains valid through the v6 licensing transition. | Lifetime remains permanently valid; self-hosted monitoring and child-resource volume are not metered under the current v6 policy. |
| Existing Relay subscriber | The continuing subscription receives Pro entitlements without a new purchase. | The existing price stays in place for as long as the subscription continues. Pro features continue after Pulse Mobile and Relay retire on 31 March 2027. |
| Legacy paid v5 license migrated into v6 outside the recurring grandfathered path | The install can still exchange into the v6 activation model without forcing a repurchase. Migration records can still preserve the original cohort for support and audit. | Self-hosted monitoring stays available; monitored-system volume is no longer sold as a paid gate on current v6 self-hosted plans. |
| Former recurring subscriber who already canceled or later lapses/cancels | A later return is treated as a new paid purchase, not as a grandfathered renewal. | The old grandfathered price does not resume automatically; current public v6 pricing applies for paid features while self-hosted monitoring remains included without a monitored-system volume gate. |
| New self-hosted v6 purchase | Community monitoring is free. Pro and Business are the current paid self-hosted plans. | Core monitoring is included by default. Paid value comes from AI, team controls, and (on Business) unlimited seats and custom branding. Relay is no longer sold. |

Support rule:
- If any self-hosted v6 install shows a finite monitored-system, guest, or child-resource volume limit after activation or migration, treat it as a bug rather than as intended policy.

## V6 Product Classification

Pulse keeps some entitlement keys for compatibility, but not every Pro
capability key is a primary v6 product pillar.

### Build On In v6

These are the current self-hosted Pro pillars that Pulse should keep
investing in, surfacing, and marketing:
- Patrol investigates issues.
- Patrol handles safe fixes through approval-backed execution and Patrol mode.
- Included team/admin extras: RBAC, audit logging, reporting, and agent
  profiles. SSO is included with Community and higher tiers.

### Compatibility-Only In v6

These remain valid runtime gates for backwards compatibility, but should not
be elevated into headline Pro marketing or generic upgrade prompts:
- `FeatureKubernetesAI` / `kubernetes_ai`
  - Keeps the legacy `/api/ai/kubernetes/analyze` route gate intact.
  - Do not present it as a primary Pulse Pro pillar on current v6 surfaces.

### Legacy / Retired Claims

These should not appear as current v6 Pro promises unless they are rebuilt
into first-class product surfaces:
- `incident memory` as a standalone feature name
- `scheduled automated fixes`
- `execution audit trail`

## Paid Feature Proof Map

Use this map before adding or changing public Pulse Pro copy. A feature is safe to sell only
when the claim has a runtime gate, presentation copy, and at least one regression proof. The
automated proof bundle also checks that ordinary self-hosted sessions stay free-first and do not
surface upgrade prompts unless the user deliberately enters a commercial path.

| Claim | Runtime source | Regression proof |
|---|---|---|
| Self-hosted monitoring is not sold by monitored-system or child-resource volume. | `pkg/licensing/features.go` and `pkg/licensing/entitlement_payload.go` normalize self-hosted limits to the current no-volume-gate policy. | `pkg/licensing/grant_claims_contract_test.go`, `pkg/licensing/activation_types_test.go`, and `internal/api/licensing_handlers_auto_migrate_test.go` prove self-hosted paid/legacy continuity does not surface finite monitored-system allowances. |
| Existing Pulse Mobile pairing and push continue until 31 March 2027; Relay does not provide remote access to the web UI. | `pkg/licensing/features.go` retains `relay`, `mobile_app`, and `push_notifications` for compatible paid payloads; relay onboarding/settings routes remain license-gated. These keys do not make Relay a plan to buy. | `pkg/licensing/features_test.go`, `pkg/licensing/entitlement_payload_test.go`, `internal/api/relay_sso_license_gating_test.go`, and `frontend-modern/src/components/Settings/__tests__/RelaySettingsPanel.runtime.test.tsx`. |
| Pro includes Patrol issue investigation and verified fix actions. | `internal/api/ai_handlers.go` gates alert-triggered analysis behind `ai_alerts` and fix/autonomy behavior behind `ai_autofix`; `internal/ai/service.go` enforces the same capabilities in service-level paths. | `pkg/licensing/features_test.go`, `internal/api/router_routes_ai_execute_stream_test.go`, `internal/api/ai_intelligence_handlers_remediation_more_test.go`, and `frontend-modern/src/pages/__tests__/AIIntelligence.test.tsx`. |
| Metric history is free on every plan. | `pkg/licensing/features.go` includes `long_term_metrics` in Community; `internal/api/router.go` (`handleMetricsHistory`) and `internal/api/availability_history_handlers.go` serve every supported range without a plan check; storage retention alone decides how far back data goes. | `pkg/licensing/upgrade_retirement_test.go`, `internal/api/router_version_tenant_metrics_test.go` (`TestHandleMetricsHistory_EveryPlanServesEveryRange`), and `frontend-modern/src/components/shared/__tests__/useHistoryChartState.test.tsx`. |
| Pro includes business/admin extras: RBAC, audit logging, reporting, agent profiles, and remote external probes. | Router and settings gates use `rbac`, `audit_logging`, `advanced_reporting`, `agent_profiles`, and `external_probe`. Audit capture is SQLite-backed in `pkg/server/server.go` and `pkg/audit/sqlite_factory.go`, while query/export remains license-gated. | `internal/api/security_regression_test.go`, `internal/api/rbac_lifecycle_test.go`, `pkg/reporting/catalog_test.go`, `pkg/licensing/upgrade_test.go`, `internal/api/contract_test.go`, and `frontend-modern/src/components/Settings/__tests__/settingsNavigation.integration.test.tsx`. |
| Pro enforces its 3-seat RBAC cap (`max_users`) while Business, Lifetime, and grandfathered licenses have unlimited seats. | `internal/api/user_limit_enforcement.go` (`enforceUserLimitForRBACAssignment`) checks seated users (`len(RoleIDs) > 0`) on `PUT/POST /api/admin/users/{username}/roles`, returning HTTP `402` (`feature: max_users`) and auditing `user_roles_seat_limit_denied`. `pkg/licensing/entitlement_payload.go` (`BuildEntitlementPayloadWithUsage`) emits `max_users` in `/api/license/runtime-capabilities` `limits` only when `status.MaxUsers > 0`. `UserAssignmentsPanel` surfaces `X of Y seats used` and Business upgrade links. | `internal/api/license_user_limit_test.go`, `pkg/licensing/entitlement_payload_test.go` (`TestBuildRuntimeCapabilitiesPayloadWithUsage_IncludesMaxUsersSeatLimit`), `frontend-modern/src/components/Settings/__tests__/RBACPaywallPanels.test.tsx`, and `frontend-modern/src/components/Settings/__tests__/UserAccessTransport.test.tsx`. |

## Feature Matrix

Legend:
- Included: `Y` / `N`
- `Y*`: Enterprise/custom only (`enterprise` tier or explicit entitlement)

This matrix reflects the entitlement keys enforced in code plus the runtime
history and limit semantics exposed through entitlements. **Relay (legacy)**
describes old `relay` payloads, not a current purchase or continuing subscriber's
plan. Continuing Relay subscribers receive the **Pro** column; the compatibility
keys and old 14-day limit remain in code without changing that policy.

| Constant | Capability Key | Display Name | Community | Relay (legacy) | Pro | Business | Cloud | Primary Gating Mechanism / Notes |
|---|---|---|:---:|:---:|:---:|:---:|:---:|---|
| `FeatureAIPatrol` | `ai_patrol` | Pulse Patrol (Background Health Checks) | Y | Y | Y | Y | Y | Patrol itself is available on Community with your own provider or local model. Higher-autonomy outcomes and fix execution are separately gated. |
| `FeatureRelay` | `relay` | Pulse Relay (Mobile Connection) | N | Y | Y | Y | Y | API route gating via `RequireLicenseFeature(..., relay, ...)` for relay settings and onboarding endpoints. |
| `FeatureAIAlerts` | `ai_alerts` | Patrol Investigates Issues and Explains the Root Cause | N | N | Y | Y | Y | API route gating via `RequireLicenseFeature(..., ai_alerts, ...)`. |
| `FeatureAIAutoFix` | `ai_autofix` | Patrol Applies Safe Fixes and Verifies the Result | N | N | Y | Y | Y | Required for governed fix execution and automatic Patrol actions. |
| `FeatureKubernetesAI` | `kubernetes_ai` | Kubernetes AI Analysis (Compatibility) | N | N | Y | Y | Y | Legacy compatibility gate for `/api/ai/kubernetes/analyze`. Not a primary marketed v6 Pro plan pillar. |
| `FeatureAgentProfiles` | `agent_profiles` | Centralized Agent Profiles | N | N | Y | Y | Y | API route gating via `RequireLicenseFeature(..., agent_profiles, ...)`. |
| `FeatureUpdateAlerts` | `update_alerts` | Update Alerts (Container/Package Updates) | Y | Y | Y | Y | Y | Included in Community tier per `TierFeatures[TierFree]`. |
| `FeatureSSO` | `sso` | Core SSO (OIDC/SAML) | Y | Y | Y | Y | Y | OIDC and SAML SSO, including group mapping to built-in roles, are included in Community tier. OIDC IdP discovery, JWKS, token exchange, and refresh requests use a 15-second HTTP client timeout on both default and custom CA clients, always refuse cloud metadata and credential endpoints (`169.254.169.0/24`, `169.254.170.0/24`, `fd00:ec2::/64`, `fd20:ce::254`, `100.100.100.200`, `192.0.0.192`, `168.63.129.16`), and allow self-hosted same-host loopback or link-local `https://` providers only when explicitly listed in `PULSE_SSO_TRUSTED_ORIGINS` (ignored in hosted Pulse Cloud). |
| `FeatureAdvancedSSO` | `advanced_sso` | Multi-Provider SSO | Y | Y | Y | Y | Y | Compatibility capability key, retained for existing entitlement payloads and included in Community to avoid an SSO tax. |
| `FeatureRBAC` | `rbac` | Role-Based Access Control (RBAC) | N | N | Y | Y | Y | Custom-role and manual user-assignment administration is gated via `RequireLicenseFeature(..., rbac, ...)`. Pro enforces its `max_users` seat cap (3 seated users with at least one assigned role) on `PUT/POST /api/admin/users/{username}/roles`, returning HTTP `402` (`feature: max_users`) when adding a new seated user at cap while still allowing edits to already-seated users or clearing roles. Business, Lifetime, and grandfathered licenses have unlimited seats. |
| `FeatureAuditLogging` | `audit_logging` | Audit Logging | N | N | Y | Y | Y | API route gating for audit query, verify, and export endpoints. |
| `FeatureAdvancedReporting` | `advanced_reporting` | PDF/CSV Reporting | N | N | Y | Y | Y | API route gating via `RequireLicenseFeature(..., advanced_reporting, ...)`. |
| `FeatureExternalProbe` | `external_probe` | External Probes | N | N | Y | Y | Y | Remote availability-check observation locations on connected agents. Local server checks remain included in Community. |
| `FeatureLongTermMetrics` | `long_term_metrics` | Metric History | Y | Y | Y | Y | Y | Compatibility key. Metric history is not plan-limited, and storage retention settings decide how far back it goes. |
| `FeatureMultiUser` | `multi_user` | Multi-User Mode | N | N | N | N | Y* | Enterprise/custom only. |
| `FeatureMultiTenant` | `multi_tenant` | Multi-Tenant Mode | N | N | N | N | Y* | Requires both `PULSE_MULTI_TENANT_ENABLED=true` and the `multi_tenant` capability for non-default orgs. |
| `FeatureUnlimited` | `unlimited` | Hosted Capacity Policy | N | N | N | N | Y* | MSP and Enterprise capacity policy marker in `pkg/licensing/features.go`. Not part of `TierCloud` defaults or a self-hosted core monitoring gate. |
| `FeatureWhiteLabel` | `white_label` | White-Label Branding | N | N | N | Y | Y* | Gates custom application header and report branding. Included on Business, MSP (hosted Pulse Cloud and provider-hosted leases), and Enterprise/custom entitlements. Provider defaults and per-client overrides render only when this entitlement is active. |

## Patrol Modes

Patrol mode decides how far Pulse can go after Patrol finds something that needs attention.

| Mode | Behavior | Plan |
|---|---|---|
| **Watch only** | Detect issues only. No investigation or fix execution. | Community / legacy Relay payload |
| **Ask first** | Investigates findings and proposes fixes. All fixes require approval before execution. | Pro / Business / hosted Cloud |
| **Safe auto-fix** | Runs approved safe fixes and verifies the outcome. Critical findings require approval by default. | Pro / Business / hosted Cloud |
| **Autopilot** | Runs eligible policy-approved fixes without approval when explicitly enabled. | Pro / Business / hosted Cloud |

## What You Get (By Plan)

### Community
- Core self-hosted monitoring included without a monitored-system volume gate.
- 90-day metric history.
- Pulse Patrol with your own provider or local model.
- Core SSO and update alerts.

### Retired Relay Subscriptions
- No new purchases.
- Existing subscribers receive Pro features at their current price for as long as their subscription continues.
- Existing paired phones and push notifications keep working until 31 March 2027.
- Relay connects the app, not the web UI.

### Pro
- Everything in Community, plus:
- Patrol investigates issues and explains the root cause.
- Patrol handles safe fixes through Patrol mode (**Ask first**, **Safe auto-fix**, or **Autopilot**) and verifies the result, using your own LLM key or a local model.
- Centralized agent profiles, scheduled PDF and CSV reporting, and commercial support.
- External availability-check probes from connected remote agents (`external_probe`). Local checks on the Pulse server stay free in Community.
- 3 named team seats. Any user with at least one assigned RBAC role counts as seated. Editing an already-seated user's roles or clearing roles stays allowed at cap, and **Settings → Security → Users** shows `X of Y seats used` with an **Upgrade for unlimited seats** link when at cap.
- RBAC and signed audit logging with SIEM webhooks.
- Eligible for the in-app **Switch to Pulse Pro** private runtime switch on systemd/LXC and digest-pinned Docker commands in **Settings → System → Plans & Billing**.
- Opt-in overnight automatic updates (`in_app` updater) on activated systemd and Proxmox VE LXC installs during a deterministic local `02:00`–`06:00` slot, with explicit `autoUpdateProConsent`, durable `pro-auto-update-state.json` state (suppressing failed versions and refusing major upgrades), Pro binary self-test verification, and host-level `PULSE_DISABLE_AUTO_UPDATE` veto. Docker and Kubernetes installs still update through their deployment manager. See [Pulse Server Automatic Updates](AUTO_UPDATE.md).
- Existing Pulse Mobile pairing and push notifications until 31 March 2027.

### Business
- Everything in Pro, plus:
- Unlimited team seats.
- Custom application header branding (your name and logo) and branded scheduled PDF and CSV executive reports (`white_label`).
- Next-business-day commercial support target.
- Eligible for the in-app **Switch to Pulse Pro** private runtime switch on systemd/LXC and digest-pinned Docker commands in **Settings → System → Plans & Billing**.

### Legacy Pro+
- Existing Pro+ entitlements remain supported for current holders, but Pro+ is no longer presented as a public self-hosted plan because monitored-system volume is no longer the paid boundary.

### Cloud
- Hosted Pulse with Pro-level capabilities and hosted lifecycle management.
- Cloud Enterprise adds internal multi-organization mode and multi-user mode.
- Hosted Pulse Cloud tenant workspaces refuse outbound connections, availability checks, address probes, and SMTP targets to private networks and shared or special-use internal ranges (`100.64.0.0/10`, `192.0.0.0/24`, `198.18.0.0/15`, `240.0.0.0/4`) as well as cloud metadata and credential endpoints (`169.254.169.0/24`, `169.254.170.0/24`, `fd00:ec2::/64`, `fd20:ce::254`, `100.100.100.200`, `192.0.0.192`, `168.63.129.16`), and ignore `PULSE_SSO_TRUSTED_ORIGINS`. Self-hosted organisations keep private-network access while still refusing those cloud metadata and credential endpoints. External watchdog (dead-man switch) ping URLs (`/api/alerts/deadman`) and configuration backup imports (`POST /api/config/import`, including `deadMan.pingUrl`) enforce that same tenant outbound policy, returning HTTP `403` without saving or staging anything (`Backup not imported.` on import) when a destination is refused. Alert webhooks, Apprise HTTP endpoints, and Cloud Companion off-site webhooks enforce that same shared cloud metadata and platform-credential floor ahead of **Allowed Private IP Ranges for Webhooks** at both URL validation and dial time (covering literals, IPv4-mapped and NAT64/6to4/Teredo transition forms, trailing-dot metadata hostnames, and resolved DNS answers), and Cloud Companion off-site webhooks also refuse private, loopback, link-local, and special-use internal ranges. Self-hosted deployments can also opt in exact `https://` same-host SSO origins over loopback or link-local gateways with `PULSE_SSO_TRUSTED_ORIGINS`.

### MSP
- **Pulse Cloud hosted MSP** offers a managed control plane and provider portal (`https://cloud.pulserelay.pro/portal`) with a 14-day free trial at [cloud.pulserelay.pro/cloud/msp/signup](https://cloud.pulserelay.pro/cloud/msp/signup) across Solo (3), Starter (5), Growth (15), and Scale (40) client workspaces, with Stripe Customer Portal plan switching and org-owner white-label branding inside each client workspace.
- **Provider-hosted MSP** is backed by a signed MSP licence, with a self-serve 60-day, two-workspace evaluation and self-serve paid plans (Solo, Starter, Growth and Scale) from **Plan** in the provider portal (see [MSP.md](MSP.md)). The provider control plane runs one isolated Pulse runtime per client workspace.
- In both MSP deployment models, the provider portal (`/portal`) shows reporting-agent recency (`last_agent_seen_at`) and flags active client workspaces whose health checks are older than 5 minutes as **Stale** (`Stale · <age>`) instead of **Healthy**, moving them into **Review**.
- In both MSP deployment models, each client runtime keeps its own data, alerts, webhooks, users, audit history, report settings, and custom header/PDF branding when `white_label` is granted.
- Scale, at 40 client workspaces, is the largest MSP plan today, with no larger MSP plan today.

## License Activation and Introspection

Pulse plan upgrades are activated locally with a license key.

- License key storage: `license.enc` under the Pulse config directory (encrypted; requires `.encryption.key` to decrypt).
- Export/import note: license files are not included in exports, so you typically re-activate after migrations.
- Pulse v6 prefers v6 activation keys, but it can migrate valid Pulse v5 Pro or Lifetime JWT-style licenses into the v6 activation model.
- If a v5 license is already persisted on disk during upgrade and no v6 activation state exists yet, Pulse will try to auto-exchange it on startup.
- If you are activating manually in v6, paste the v6 activation key shown on the hosted checkout success page. A backup copy is also sent by email. You can also paste a valid v5 Pro or Lifetime license key and Pulse will try to exchange it automatically.
- If activation or migration fails, use the [recovery distinctions below](#activation-succeeds-but-pro-features-are-unavailable) before applying the key again. Self-serve retrieval is for recovering a key, not installing the Pro runtime.

### Renewing a plan bought before Pulse 6

Monthly and annual plans bought with a Pulse 5 style license key renew with a new key. Pulse emails the new key when the renewal is paid. The old key has reached its end date by then, and Pulse keeps Pro features on for 7 days after that date. Add the new key within those 7 days to avoid an interruption.

- **Pulse 6:** open **Settings → System → Plans & Billing** (**Plan** tab), expand **Enter a license key → Paste or clear a license key**, paste the new key and click **Apply key**. Pulse exchanges it into the v6 activation model, which renews by itself, so you only do this once.
- **Pulse 5:** open **Settings → Pulse Pro**, paste the new key into **License Key** and click **Activate License**. Pulse 5 keys do not renew themselves, so repeat this at each renewal, or upgrade to Pulse 6.

The renewal email is not a duplicate purchase, and you do not need to buy again. If the email is missing, use the self-serve key retrieval linked from the purchase email rather than starting a new checkout.

### If a subscription payment fails

When a Pro subscription payment fails, the licence server places the subscription in a 14-day functional grace period (matching Stripe's retry window) so paid features stay on while you update your payment method (card, Link, or PayPal). That 14-day window is separate from the 7-day local grace after an expired Pulse 5 style key and the 7-day recovery-only window after a voluntary cancellation.

- **Banner on every page:** Pulse shows a warning banner (**Your last Pulse Pro payment failed**) with the full date paid features stay on until and an **Update your payment method** link to <https://pulserelay.pro/manage>. You can dismiss the banner for the current browser session. It returns if a later failed payment starts a new grace window, and re-checks every minute so it clears automatically once the payment recovers. Grace-end date formatting and active-window checks anchor to live Pulse server wall time (from same-origin non-cached HTTP `Date` headers and WebSocket `pong` heartbeats) so workstation browser clock skew does not shift when the banner appears or expires (published releases through v6.10.0 do not yet include this server-clock anchoring).
- **Plans & Billing:** in **Settings → System → Plans & Billing** (**Plan** tab), the status line replaces the bare `Grace until` note with **Last payment failed. Pro stays on until \<date\>. Update your payment method**.
- **Updating your payment method:** open <https://pulserelay.pro/manage>, request a one-time code to the licence email address, and update your payment method in Stripe. You do not need to re-apply or clear your licence key in Pulse.
- **Distinct from key-expiry grace:** `payment_failed` is set only when the licence server declares a failed-payment grace period (`SubStateGrace`), not for local grace after an expired key or grant. Commercial posture exposes `payment_failed` and `payment_grace_end` with no payment amount, card, or invoice details.

### Activation succeeds but Pro features are unavailable

**An accepted key and an installed Pro runtime are separate requirements.**
Open **Settings → System → Plans & Billing** (`/settings/pulse-intelligence/billing/plan`, **Plan** tab) on the intended Pulse instance and organisation.
Read the current plan, runtime notice and specific error before changing anything:

- **The plan is active, but “Pro runtime missing” or “Pulse Pro runtime required”
  is shown:** public GitHub archives and the public `rcourtman/pulse` image are
  Community builds. They can accept a licence, but applying it again does not
  install the private Pro runtime. On Patrol (shown directly in the header
  beside **Watch only**), Patrol's container update risk setting, **Audit Log**,
  and **Audit Webhooks**, the **Pulse Pro runtime required** notice provides a
  **Switch to Pulse Pro** button that opens this **Plan** tab directly. On
  eligible systemd and Proxmox VE LXC
  installs, this same **Plan** tab shows a **Switch this install to Pulse Pro**
  card (`GET /api/updates/pro-runtime`, `POST /api/updates/pro-runtime/apply`)
  with **Switch to Pulse Pro**, which downloads the signed Pro binary, creates a
  rollback backup, and restarts Pulse in place while preserving your data and
  configuration. On eligible Docker installs, the **Switch this container to
  Pulse Pro** card provides digest-pinned private image commands for your Docker
  host. When an automatic switch is not offered (for example `older_release`,
  `prerelease_only`, `source_build`, `unsupported_deployment`, `not_eligible`,
  or `unavailable`), Pulse explains why instead of downgrading or installing a
  preview build on the stable channel. See
  [Switching from Community to the Pulse Pro Runtime](AUTO_UPDATE.md#switching-from-community-to-the-pulse-pro-runtime).
  To install or retrieve the private runtime manually, use **Open Pulse Pro
  downloads**, or open <https://pulserelay.pro/download.html> yourself and enter
  the existing activation key only in that trusted page. Choose the private
  image or archive for your deployment, follow
  [existing-installation preparation](AUTO_UPDATE.md#manual-update-methods), and
  preserve the configuration, data, keys and service identity. Do not replace
  an existing private image with the public image or buy another licence to fix
  this mismatch.
- **The key is rejected, expired or cannot be verified:** retain the specific
  message. A key-format error, an unavailable licence service and a build without
  a validation key need different remedies; none is proof that your purchase is
  missing. After correcting the named cause, expand **Enter a license key → Paste
  or clear a license key** and use **Apply key** for the intended key correction or
  supported legacy migration. Do not use **Clear key** as a diagnostic
  reset, delete licence files or change unrelated authentication settings.
- **Plan status cannot be loaded:** the read is unavailable, not proof that the
  licence was removed or the subscription ended. Keep the original error and
  time rather than repeatedly applying a key, clearing it or starting checkout.

After a deliberate runtime change, check the running edition, loaded plan and
the particular capability you needed. A successful download, activation banner
or server restart alone does not establish that the private runtime is running
or that monitoring recovered. Licence activation does not upgrade installed agents.

Keep activation keys, licence files, account links, session cookies and full
configuration private. Do not paste them into shell commands, URLs or public
reports. For a technical report, use the running version, deployment type,
displayed runtime/plan and locally redacted error; unknown is valid. Use the
private account/support route for purchase, payment or licence-ownership disputes,
not a public issue containing account evidence.

### Feature Status API

You can inspect active feature gates, licence status, and compiled runtime support via:
- `GET /api/license/status` (admin, `settings:read`): returns the active licence status including licensee email, plan, expiry, and payment state.
- `GET /api/license/features` (authenticated): returns the feature map including keys like `relay`, `ai_alerts`, `ai_autofix`, `agent_profiles`, `external_probe`, and `multi_tenant` so you can conditionally enable paid workflows safely.
- `GET /api/license/entitlements` (authenticated): returns active plan, capabilities, and limits, omitting `licensed_email`, `expires_at`, `days_remaining`, `in_grace_period`, `grace_period_end`, and `payment_failed` for API tokens without `settings:read`.
- `GET /api/license/commercial-posture` (authenticated): returns `payment_failed`, `payment_grace_end`, subscription state, and trial end without licensee email, licence expiry, or capabilities so the global payment-failed banner works on kiosk sessions.
- `GET /api/license/runtime-capabilities` (authenticated): returns the active `capabilities`, `limits` (including `max_users` when a finite seat cap applies, and omitted on unlimited Business, Lifetime, Community, and grandfathered licenses), `hosted_mode` (plus `cloud_portal_url` when running in a hosted workspace so the UI renders the top-left **Portal** return link), `runtime` build identity (`community` or `pro`), and any `blocked_capabilities` that are licensed but require the Pulse Pro runtime binary.
- `GET /api/license/monitored-system-ledger`, `POST /api/license/monitored-system-ledger/explain`, and `POST /api/license/monitored-system-ledger/preview` (`monitoring:read`): return and explain the counted monitored-system ledger without exposing it to report-only agent tokens.
- `GET /api/updates/pro-runtime` (admin, `settings:read`): reports whether an activated Community install can switch in place or via digest-pinned Docker commands, or returns a typed `reason` when a switch is not offered.

## Deep Dives

- [Pulse Patrol Deep Dive](PATROL_ARCHITECTURE.md)
- [Pulse Assistant Deep Dive](ASSISTANT_ARCHITECTURE.md)
- [Pulse Intelligence overview](AI.md)
