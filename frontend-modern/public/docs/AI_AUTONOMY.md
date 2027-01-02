# Pulse Intelligence Modes and Safety Configuration

This guide covers how to configure Patrol mode and the safety guardrails that apply before Pulse can change infrastructure.

For a general overview of Pulse Intelligence, see [AI.md](AI.md). For plan-level feature availability, see [PULSE_PRO.md](PULSE_PRO.md).

---

## Patrol Mode Is the Control

**Patrol Mode** decides what Patrol may handle automatically after it finds an
issue: watch only, ask before changes, handle safe fixes, or use policy
autopilot. Patrol mode is configured on the **Patrol** page.

The in-app Pulse Assistant chat, and its separate chat action setting, have been
retired. Pulse Mobile's chat keeps the level saved before then until the app
retires on 31 March 2027 (see [Pulse Mobile chat control level](#pulse-mobile-chat-control-level)).

---

## Patrol Modes

Patrol mode sets how far Pulse can go when Patrol finds something that needs attention.

| Mode | Key | Detect | Investigate | Fix warning-level issues | Fix critical issues | Plan |
|-------|-----|:------:|:-----------:|:------------------------:|:-------------------:|------|
| **Watch only** | `monitor` | Yes | No | No | No | Community |
| **Ask first** | `approval` | Yes | Yes | Approval required | Approval required | Pro / Business / Enterprise / legacy Pro+ / Cloud / MSP |
| **Safe auto-fix** | `assisted` | Yes | Yes | Low-risk actions run automatically | Approval required | Pro / Business / Enterprise / legacy Pro+ / Cloud / MSP |
| **Autopilot** | `full` | Yes | Yes | Eligible actions run automatically | Eligible actions run automatically | Pro / Business / Enterprise / legacy Pro+ / Cloud / MSP |

- **Watch only**: Patrol creates findings but takes no action. This is the Community baseline and the default without Pro. Suitable for learning what Patrol detects before enabling investigation or fix execution.
- **Ask first** (Pro and above): Patrol investigates findings and proposes fixes. All fixes queue for manual approval before execution, and background Patrol plans stay open for approval for 24 hours.
- **Safe auto-fix** (Pro and above): Low-risk fixes for warnings run automatically. Critical findings still require approval. This is the recommended starting point for most Pro, Business, MSP, Enterprise, and legacy Pro+ users who enable fix execution.
- **Autopilot** (Pro and above): Eligible actions run without approval, also for critical findings. Activation requires an explicit human-session acknowledgement and a Pro, Business, Enterprise, legacy Pro+, Cloud, or MSP license. Recommended only for environments with thorough alert coverage.

Relay is no longer sold, and Pulse Mobile and Relay retire on 31 March 2027. Continuing Relay subscribers receive Pro entitlements, including Pro Patrol modes, at their current price while their subscription continues.

On Pro, an install that has never chosen a mode runs **Ask first**, so new warning and critical findings are investigated without an extra step. Until you choose, the Patrol page explains this and offers to keep Ask first or switch to Watch only; either choice is saved and the notice goes away. Investigations use your AI provider and count toward the 30-day budget. A mode you have saved, including Watch only, is never changed.

### Actions that may run by themselves

Every other action waits for your approval in every mode. That includes starting,
stopping or rebooting a VM or LXC container, starting or stopping a Docker
container, and every TrueNAS app action.

| Action | Safe auto-fix | Autopilot |
|---|:---:|:---:|
| Restart a Docker or Podman container | Yes | Yes |
| Update a Docker or Podman container | Yes | Yes |
| Clear the APT package cache on a machine that is low on disk space | Yes | Yes |
| Look for or install APT package updates | No | Yes |

An update always waits for you when it goes through a Compose file or covers a group
of containers behind a VPN. Patrol also never restarts or updates the container that
Pulse itself runs in without asking.
Updates that you let Patrol install on a schedule follow
[their own rules](AI.md#let-patrol-install-updates), not this table.

### Configuration

**UI:** **Patrol → Overview → Mode and automation**

**API:** Use an **instance-wide** (unbound or `default`-bound) administrator API token with `settings:write` in the
[private header file](API.md#api-token-recommended). This endpoint requires
that scope even for GET. A `monitoring:read` token is not sufficient, and API tokens bound to a non-default organization or browser sessions without instance-administrator privileges are refused with HTTP `403` (`Admin privileges required`). For a
one-off read, you can instead open the path in your signed-in instance-administrator
browser without extracting its cookie. There is no shared example password
to configure or substitute into these commands.

Define the [API guide's `pulse_api` helper](API.md#api-token-recommended)
in the same Bash session before using these examples (curl 7.76 or later).
It is local example code, not an installed Pulse command. Each call sends one
request, prints only the HTTP status and saves the response to a new owner-only
file, preserving earlier responses. It uses a five-second connection limit and
a twenty-second whole-request limit, ignores local curl defaults and does not
follow redirects or retry.

These are separate operations, not a script to run from top to bottom. Read
the current settings first, then inspect the reported private response file:

```bash
pulse_api GET /api/ai/patrol/autonomy
```

The next command **changes Patrol mode**, not just connection health. Use it
only when you intend to enable investigation and queue fixes for approval on
a plan with that capability. The API retains `autonomy_level` for compatibility:

```bash
pulse_api PUT /api/ai/patrol/autonomy <<'JSON'
{"autonomy_level":"approval","investigation_budget":15,"investigation_timeout_sec":600}
JSON
```

Activating **Autopilot** (`"autonomy_level": "full"`) via `PUT /api/ai/patrol/autonomy` also requires an active `acknowledgement_id` created in the same authenticated human session via `POST /api/ai/patrol/autonomy/acknowledgements` (and revocable via `DELETE /api/ai/patrol/autonomy/acknowledgements/{id}`). Both acknowledgement endpoints require instance-administrator access, `settings:write`, and a human browser session rather than an API token.

The helper's loopback origin is for requests made on the Pulse host. For remote
use, change the origin and protocol restriction **in the helper** as the API
guide describes, using your Pulse **HTTPS** URL with certificate verification
enabled. Do not add `--insecure`, verbose/trace output or redirect following.

Inspect settings and error bodies privately; share only a relevant redacted
error, never the response file, token or cookie. A nonzero exit, including HTTP
401, 402 or 403, is not evidence that a change was saved. A partial response
is not a complete settings result, and HTTP success is not proof of the
effective mode or completed investigation. After an uncertain write, read the
saved settings before retrying: a timeout or lost response can occur **after
a change was applied**. If that read is unavailable, stop rather than repeat
the write. Check the saved and effective Patrol mode on the Patrol page;
licence and policy enforcement still apply.

### License Requirements

- `monitor`: Available on all plans. Community installs can run Patrol in Watch only mode with BYOK.
- `approval`, `assisted`, and `full`: Require the `ai_autofix` capability (Pro, Business, Enterprise, continuing Relay, legacy Pro+, or Cloud license, as well as MSP plans).

Without the `ai_autofix` capability, the effective Patrol mode is clamped to `monitor` at runtime, regardless of the saved configuration. If you previously had a Pro license and downgraded, your saved setting is preserved but enforcement reverts to `monitor`.

Activating a Pro, Business, or MSP licence on the public Community build still leaves `ai_autofix` blocked (`paid_runtime_required`) and effective Patrol mode clamped to `monitor` until the installation runs the private Pulse Pro runtime. The Patrol header displays **Pulse Pro runtime required** directly beside **Watch only** (and the container update risk notice in Patrol settings shows the same runtime notice) with a **Switch to Pulse Pro** button that opens **Settings → System → Plans & Billing** (`/settings/pulse-intelligence/billing/plan`, **Plan** tab). From the **Plan** tab, switch in place on eligible systemd or Proxmox VE LXC installs (**Switch this install to Pulse Pro**), get registry-login-first Docker commands that save the digest-pinned `PULSE_IMAGE` in `.env` before pulling and recreating (**Switch this container to Pulse Pro**), or select **Open Pulse Pro downloads** (`https://pulserelay.pro/download.html`) on deployments the Plan tab cannot switch. Preview (`beta`/`rc`) builds automatically resolve their matching Pulse Pro preview channel (`rc`) instead of refusing the switch against an older stable release. Do not buy another licence or reset data to clear the runtime gate. See [Switching from Community to the Pulse Pro Runtime](AUTO_UPDATE.md#switching-from-community-to-the-pulse-pro-runtime).

---

## Pulse Mobile chat control level

The control level governs Pulse Mobile chat queries and action planning, not
Patrol's autonomy or permission to execute infrastructure work. The web
settings page that edited it was retired with the in-app chat; the saved value
still applies to Pulse Mobile until the app retires on 31 March 2027.

| Mode | Key | Query | Plan infrastructure actions | Availability |
|------|-----|:-----:|:---------------------------:|--------------|
| **Read-only** | `read_only` | Yes | No | Community |
| **Ask first** | `controlled` | Yes | For operator review in **Alerts → Actions** | Community |

Chat does not execute the plans it saves. A legacy saved `autonomous`
preference acts as **Ask first** and keeps its stored value and existing
entitlement checks for older clients. It does not bypass approval. Web settings
saves never rewrite that preference. Unknown values fail closed to read-only.
Patrol mode and Autopilot acknowledgements remain separate.

To keep chat and Patrol away from a specific guest, lock it: open the guest,
choose **Manage**, turn on **Never auto-remediate** under Operator overrides,
and save. Pulse then refuses typed actions that target that resource, including
approved ones (see [Keep a Resource Off-Limits](#keep-a-resource-off-limits)).

### Configuration

**API only.** This intentionally changes Pulse Mobile chat action planning
access. Use the same private **instance-wide** (unbound or `default`-bound) administrator header file with `settings:write`.
The token must also have permission to change settings, and non-default organization-bound tokens receive HTTP `403` (`Admin privileges required`). Read
`control_level` from `GET /api/settings/ai` (which also requires an instance-wide token with `settings:read` or an instance-administrator session with settings read permission) afterwards to confirm the saved
value. Do not use a write as an authentication test.

Use the same `pulse_api` helper defined above, with its private response file
and request limits. Supporting PUT in the helper grants no additional access.
If the response is lost, read the saved `control_level` before deciding
whether another change is needed; do not repeat the write blindly.

```bash
pulse_api PUT /api/settings/ai/update <<'JSON'
{"control_level":"controlled"}
JSON
```

### Reviewing plans (Ask first)

1. Chat requests a typed action for an explicitly identified resource with
   the advertised capability.
2. Pulse saves the canonical plan in **Alerts → Actions** without requesting execution.
3. Review the target, operation, approval policy and expiry in **Actions**.
4. Use the existing authorised approval and run controls; the chat control
   level grants no additional access or automatic approval.
5. Read the recorded execution and independent verification outcome before
   concluding that the operation worked. Do not repeat an uncertain operation.

Viewing or reviewing governed actions in **Actions** requires administrator
privileges or a role or API token granted action-approval access
(`settingsCapabilities.actionApprove`). Sessions without that access do not
request action lists or Patrol autonomy status, hide the **Refresh** button and
**Open**/**History** tabs, and see **Action review requires approval access**.
Checking Patrol's Watch-only status (`/api/ai/patrol/autonomy`) on **Actions**
also requires instance-administrator `settings:write` authority, so scoped
non-admin approvers do not trigger `403` responses.

---

## Investigation Configuration

When Patrol mode is `approval`, `assisted`, or `full`, Patrol investigates findings. These parameters tune investigation behavior:

| Stored config key | API field (`/api/ai/patrol/autonomy`) | Default | Range | Description |
|---------|---------|---------|-------|-------------|
| `patrol_investigation_budget` | `investigation_budget` | 10 | 5-30 | Maximum evidence-tool calls per investigation. Patrol derives a separate model-response safety ceiling. |
| `patrol_investigation_timeout_sec` | `investigation_timeout_sec` | 600 (1500 for subscription CLIs) | 60-1800 | Maximum seconds per investigation. Subscription agent CLIs (`codex-subscription`, `claude-subscription`) default to 1500 seconds (25 minutes) when unset. |

The following limits are fixed in the runtime and cannot be changed: up to 3 investigations run in parallel on API providers, Ollama and local subscription agent CLIs (`codex-subscription`, `claude-subscription`) run 1 investigation at a time so that investigations do not use up each other's time limit waiting for the model (`GetPatrolInvestigationConcurrency()`), and up to 64 additional findings can wait in memory for a free slot, prioritised critical-first then longest waiting (`maxDeferredInvestigations`, cleared on restart). Patrol also enforces up to 3 attempts per finding (a run that the AI provider never answered does not count), a 1 hour default cooldown between investigation attempts, a 20 minute cooldown after a failed fix or failed fix verification, and a 10 minute cooldown after a timed-out outcome. Runs that fail before producing a conclusion, are interrupted by a restart, or end with unknown fix verification carry no extra cooldown and wait for the next scheduled Patrol cycle.

Background Patrol action plans, including refreshed Patrol plans, stay open for approval for 24 hours before expiring, matching investigation retention. Direct API and interactive action plans keep the 5-minute default expiry. Live freshness, policy, and emergency-stop checks still run when an approved plan executes. Pending approval expiry ticks and liveness checks in the UI anchor to live Pulse server wall time (synced from same-origin non-cached HTTP `Date` headers and live WebSocket `pong` timestamps, never snapshot `lastUpdate` timestamps), so workstation browser clock skew cannot mark live approvals as expired. Server-issued Patrol investigation start times and thread message ages also anchor to live Pulse server wall time, while the 60-second **Re-investigate** button cooldown stays on local elapsed time so workstation clock skew neither locks out re-investigation nor bypasses the cooldown. Published releases through v6.10.0 do not yet include this server-clock anchoring.

---

## Safety Guardrails

Regardless of Patrol mode, Pulse enforces multiple safety layers:

### Blocked Commands

Certain destructive commands are always blocked (defined in `pkg/aicontracts/safety.go`):
- Disk format/partition operations
- Cluster-wide destructive operations
- Commands that could cause data loss

### Risk Classification

Proposed fixes are classified by risk level in the approval system. Risk classification is surfaced in approval requests so operators can make informed decisions.

### Circuit Breaker

If the AI provider experiences consecutive failures, the circuit breaker (`internal/ai/circuit/breaker.go`) trips and temporarily disables AI operations. It auto-resets after a cooldown period.

### Discovery-Before-Action

The AI runtime cannot operate on resources it hasn't first discovered. This prevents hallucinated resource IDs from reaching infrastructure commands.

### Verification-After-Write

An execution receipt reports only what the executor ran, not that the underlying problem is resolved. Patrol tracks independent verification separately in the canonical action record (`ActionResultV2`) rather than inferring verification from a tool-call sequence or forcing an unrelated read after every write. See [Shared AI runtime safety model](ASSISTANT_SAFETY.md#evidence-and-outcomes).

### Keep a Resource Off-Limits

To stop Pulse acting on a specific guest, host or container, open its drawer, choose **Manage**, turn on **Never auto-remediate** under Operator overrides, confirm the prompt, and click **Save overrides**. Pulse then refuses typed actions that target that exact resource: chat declines to plan one when it can read the lock, Patrol will not run one, and the action lifecycle checks the lock again before it runs an action that was already planned, even when approved. The lock covers that resource only, not its host or other resources, and it does not stop read-only investigation. Turn it off and save again when you want Pulse to act on the resource again. A resource whose lifecycle is Retired is blocked the same way until the lifecycle is set back to Active.

Changing or clearing the **Never auto-remediate** lock, **Lifecycle** state (`Retired`), or automatic remediation policy through `PUT` or `DELETE /api/resources/{id}/operator-state` requires `monitoring:write` for API tokens, or administrator privileges (or an explicit `approve` action grant) for browser and proxy sessions. Callers without that authority receive HTTP `403` if their edit alters any of those remediation fields, while non-remediation fields such as notes or maintenance windows can still be saved when the existing lock and lifecycle values remain unchanged. In the **Manage** tab, **Clear all overrides** asks for inline confirmation (**Clear overrides**) before deleting saved state, load failures show **Operator overrides unavailable** with **Retry overrides** and pause editing so existing locks are not overwritten, and read-only sessions show configured daily-hours windows in the automatic-remediation summary (for example, `Limited (1 action, 01:00–05:00 UTC)`).

---

## Recommended Progression

For new deployments, gradually increase Patrol mode:

1. **Start with Watch only** — Run Patrol for a few cycles to see what it detects. Dismiss false positives.
2. **Move to Ask first where available** — Enable investigation. Review proposed fixes to build confidence.
3. **Use Safe auto-fix when fix execution is enabled** — Let Patrol execute warning-level fixes while you approve critical fixes.
4. **Consider Autopilot** — Only if your environment has comprehensive alerting and you trust the fix patterns.

---

## Monitoring AI Activity

### Prometheus Metrics

On the separate Prometheus metrics listener (`docs/monitoring/PROMETHEUS_METRICS.md`), three metric families cover Patrol execution, AI runtime guardrails, and governed action outcomes:

- **Patrol runtime and attention metrics (`pulse_patrol_*`):** `pulse_patrol_run_total`, `pulse_patrol_circuit_block_total`, `pulse_patrol_finding_rejected_total`, `pulse_patrol_investigation_outcome_total`, `pulse_patrol_fix_verification_total`, `pulse_patrol_triage_flags`, `pulse_patrol_triage_quiet_total`, `pulse_patrol_scoped_dropped_total`, `pulse_patrol_scoped_dropped_final_total`, `pulse_patrol_stream_resume_outcome_total`, `pulse_patrol_stream_resync_reason_total`, `pulse_patrol_stream_replay_events_total`, `pulse_patrol_stream_replay_batch_size`, `pulse_patrol_stream_subscriber_drop_total`, `pulse_patrol_attention_items`, `pulse_patrol_attention_oldest_age_seconds`, `pulse_patrol_attention_acknowledgement_latest_seconds`, and `pulse_patrol_calm_evaluation_timestamp_seconds`. These register lazily when Patrol or the attention projection records its first observation.
- **AI loop and safety counters (`pulse_ai_*`):** `pulse_ai_agentic_iterations_total`, `pulse_ai_strict_resolution_block_total`, `pulse_ai_routing_mismatch_block_total`, and `pulse_ai_phantom_detected_total`.
- **Operational Trust action counters (`pulse_operational_trust_*`):** `pulse_operational_trust_action_offers_total` and `pulse_operational_trust_action_verification_total`.

For current Patrol run detail, finding investigation state, and provider circuit-breaker status, use the Patrol UI or the API endpoints below.

### Cost Tracking

Token usage and estimated costs are tracked per provider:
- **UI:** Settings → Pulse Intelligence → Provider & Models → Provider Usage & Spend
- **API:** `GET /api/ai/patrol/cost-preview` and `GET /api/ai/patrol/model-guidance` require `settings:read`. `GET /api/ai/cost/summary` and `GET /api/ai/cost/export` require an instance administrator with `settings:read`, and `POST /api/ai/cost/reset` requires an instance administrator with `settings:write`. For API tokens, `/api/ai/cost/summary`, `/api/ai/cost/export`, and `/api/ai/cost/reset` require an instance-wide (unbound or `default`-bound) token and refuse non-default organization-bound tokens with HTTP `403` (`Admin privileges required`).
- [How the 30-day budget (USD) works](AI.md#cost-tracking) and why estimated spend can differ from your bill.

### Patrol and Circuit Status

- **API:** `GET /api/ai/patrol/status` (`ai:execute`) for current Patrol runtime status
- **API:** `GET /api/ai/patrol/runs`, `GET /api/ai/patrol/runs/{id}`, and `GET /api/ai/patrol/stream` (`ai:execute`) for recent Patrol run history and live streaming. Host-command tool output (`include=tool_calls` and stream tool output) is withheld unless the caller also holds `execute` action authority.
- **API:** `GET /api/ai/patrol/findings` (`ai:execute`) for active findings and investigation status. `DELETE /api/ai/patrol/findings` and standing suppression rules (`POST /api/ai/patrol/suppress`, `POST /api/ai/patrol/suppressions`, and `DELETE /api/ai/patrol/suppressions/{id}` for non-`finding_` rules) require an organisation administrator with `ai:execute`.
- **API:** `POST /api/ai/patrol/run` requires an instance administrator with `ai:execute`. `POST /api/ai/patrol/preflight` and `POST /api/ai/patrol/readiness` require an instance administrator with settings write permission and `settings:write`. For API tokens, all three routes require an instance-wide (unbound or `default`-bound) token and refuse non-default organization-bound tokens with HTTP `403` (`Admin privileges required`).
- **API:** `GET /api/ai/circuit/status` (`ai:execute`) for AI provider circuit breaker state
- **Prompt-context notes and objectives:** Creating, updating, or deleting Patrol objectives (`/api/ai/patrol/objectives`), saving or modifying guest knowledge notes (`/api/ai/knowledge/save`, `/delete`, `/import`, `/clear`), setting finding notes (`/api/ai/patrol/findings/note`), and attaching free-text notes on `/api/ai/patrol/dismiss` or `/api/ai/patrol/resolve` require `execute` action authority in browser or proxy sessions (and `ai:execute` for API tokens) because that text enters Patrol's prompt context. Missing authority returns HTTP `403` (`action_capability_denied`).

---

## Related Documentation

- [Pulse Intelligence Overview](AI.md) — Full Pulse Intelligence system documentation
- [Plans and Entitlements](PULSE_PRO.md) — Feature availability by plan
- [API Reference](API.md) — Complete API documentation
- [Pulse Patrol Deep Dive](PATROL_ARCHITECTURE.md) — Technical architecture details
