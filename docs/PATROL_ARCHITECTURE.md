# Pulse Patrol deep dive

How a Patrol run actually works, for readers who want more than the overview
in [AI features](AI.md).

The short version is that Patrol pairs deterministic triage and verification
with a single model-owned agentic analysis loop. The model owns diagnosis and
finding decisions during the run, while deterministic checks bound triage,
stale-finding reconciliation, and fix verification.

## A run, end to end

A Patrol analysis cycle moves through the following stages. Each is described
in more detail below.

1. A pre-flight budget check (`CheckBudget("patrol")`), which fails fast before
   any context is built.
2. Guest intelligence gathering (`gatherGuestIntelligence`, bounded to five
   seconds), covering discovery and reachability probing.
3. Deterministic triage (`runDeterministicTriageState`), which computes flags,
   capacity forecasts, and quiet-state context for the run.
4. Focused seed context assembly (`buildTriageSeedSectionsState` and
   `assembleSeedWithinBudget`), with automatic tighter-budget retries if the
   provider reports a context-window error.
5. Core active-finding snapshotting (`establishCoreFindingSnapshot`) and the
   agentic tool loop (`ExecutePatrolStream`), where the model calls tools,
   files findings, and records explicit assessments.
6. Post-run reconciliation in `internal/ai/patrol_run.go`: flagging omitted
   active-finding assessments, stamping deterministic capacity forecasts,
   folding alert mirrors, auto-reconciling stale findings, cleaning up old
   resolved findings, recovering stuck or timed-out investigations, and
   reviewing active alerts.

## Budget check first

The budget check runs before context assembly and before a chat service is
acquired. A run that cannot afford to complete is stopped at the cheapest
possible point rather than after the expensive work.

During execution, `ExecutePatrolStream` and `ExecuteInvestigationStream` also
record each turn's token usage into the cost store at the provider-response
boundary before the agentic loop's mid-run budget check runs, so spending
limits see in-flight Patrol spend. Interrupted Anthropic streams still emit a
`UsageEvent` for already-billed tokens without marking the turn complete.
Context-window retries accumulate spend across attempts without double-counting
turns already recorded during the loop, and keep per-turn usage slices
(`TurnUsages`) so fallback accounting preserves tiered model pricing and
per-tier cache write/read rates.

## Guest intelligence

Discovery and reachability probing run before the seed context is built, with a
five-second timeout, so the context the model receives already reflects which
guests are reachable. Scoped Patrol runs (`gatherGuestIntelligenceForScope`)
limit discovery and reachability probing to in-scope guests rather than probing
the entire fleet, while whole-estate runs keep full fleet coverage.

## Deterministic triage and seed context

Triage narrows the surface first, and the seed context is then built from what
triage returned rather than from everything Pulse knows. This keeps the
model's starting context focused on what looks interesting.

Quiet infrastructure with positive resource coverage still goes through the
configured model. Patrol does not skip the model when nothing looks wrong on a
populated estate, because "nothing is wrong" is itself a judgement worth making
explicitly. When a full check covers zero resources (`ResourcesChecked == 0`),
however, Patrol skips provider analysis and records an incomplete error run
(`errorCode: "no_resources"`, `"No resources checked"`) rather than claiming a
healthy verdict. On history load, `correctEmptyPatrolVerdict` corrects earlier
persisted zero-resource `healthy` runs to `error`, and `PatrolService.GetStatus`
requires zero run errors and positive `resourcesChecked` after the first run
before reporting `Healthy` or the calm Inbox state.

For host capacity checks, `patrolHostFilesystemReadings` in
`internal/ai/patrol_host_filesystems.go` evaluates current agent mount readings
against their configured fill thresholds (`GetHostFilesystemPolicy`) and carries
high-pressure mounts through the model briefing, run history, and Patrol Inbox
even when the check files no finding. That keeps a single high filesystem
reading visible while the alert engine waits for its next sample.

The turn budget for the agentic loop is a fixed execution limit, independent of
heuristic flags or inventory size: `patrolDetectionMaxTurns` in
`internal/ai/patrol_ai.go` grants `4` turns for an explicit quick run
(`PatrolDepthQuick`) and `40` turns otherwise.

## The agentic loop and explicit assessments

The model runs an agentic loop with tool access. Findings and assessments are
recorded through tool calls during the loop rather than parsed out of prose
afterwards, so a finding exists because the model deliberately filed it.

Patrol detection and investigation scope exposed tool schemas to active estate
capabilities through `PulseToolExecutor.IntegrationPresence()` in
`internal/ai/tools/executor.go`, combining configured integrations
(`ConfiguredIntegrations` for Proxmox VE, PBS, PMG, TrueNAS, Proxmox guest
Docker discovery, and connection-health records) with observed runtime
inventory. Startup or unpopulated estates fail open until runtime inventory
arrives, configured-but-disconnected integrations retain their tools, Proxmox
estates keep `pulse_storage` for pools, snapshots, backups, and replication,
explicit `PatrolAnalyzeDocker` and `PatrolAnalyzeStorage` flags stay
authoritative, and filtered manifests keep deterministic tool order.

The original conversation owns diagnosis and finding decisions. Patrol does not
launch a separate follow-up model session to infer missing verdicts from old
finding excerpts or signal counts. When an active seeded finding finishes a run
without an accepted verdict, `patrolMissingAssessmentIDs` leaves that omission
explicit and records an incomplete-assessment error on the run.

`ExecutePatrolStream` reuses the `patrol-main` session for sidebar forensics
without loading it back into the next stateless run. On both success and error
exits, it batch-appends and trims that session (`AppendMessagesAndTrim`) to at
most `200` messages (`maxPatrolSessionMessages`) so repeated failures cannot
grow the session file without bound; the canonical forensic log remains the
`PatrolRunRecord` history.

## Deterministic signal detection and verification

Deterministic signal detection lives in `DetectSignals` and
`SignalThresholdsFromPatrol` in `internal/ai/patrol_signals.go`. It scans
completed tool call output for known problem signals without depending on model
judgement.

The signal types are:

| Signal | Meaning |
|---|---|
| `smart_failure` | A disk reporting SMART failure |
| `high_cpu` | Sustained CPU above the threshold |
| `high_memory` | Sustained memory above the threshold |
| `high_disk` | Disk or pool usage above the threshold |
| `backup_failed` | A backup job that failed |
| `backup_stale` | No backup inside the staleness window |
| `guest_unreachable` | A guest that failed reachability probing |

Thresholds come from your own alert configuration rather than from a separate
set of numbers, so detection agrees with what Pulse would alert on.
`SignalThresholdsFromPatrol` maps your configured alert thresholds onto the
signal thresholds, falling back per field to these defaults when a value is
not configured.

| Threshold | Default |
|---|---|
| Storage warning | 75% |
| Storage critical | 95% |
| High CPU | 70% |
| High memory | 80% |
| Backup staleness | 48 hours |

Backup staleness has no user-facing setting and always uses the default.

Fix verification does not use these signals, because finding no signal is not
evidence that a problem is over. `verifyFixDeterministically` in
`internal/ai/patrol_findings.go` looks for evidence of recovery instead, for the
keys declared in `hasDeterministicVerifierForKey`. `backup-failed` needs a
backup that worked since the failure, `smart-failure` needs that disk to pass
its health check, and `backup-stale`, `cpu-high`, `memory-high`, `disk-high` and
`guest-unreachable` read the current state. Without that evidence the result is
inconclusive. Both the resolve gate and stale-finding reconciliation consult
`hasDeterministicVerifierForKey` before accepting a finding as resolved. The model can't close a CPU,
memory or disk finding while the current reading is still high, but it can when
there is no usable reading. Offline
Patrol quality evaluations in `internal/ai/eval/patrol_quality.go` use
`DetectSignals`.

## Investigation

A finding may be investigated after it is filed. Investigation is a separate
loop from the run that produced the finding, coordinated through the
`InvestigationOrchestrator` contract in `pkg/aicontracts/interfaces.go`.

Whether a finding is investigated at all depends on your autonomy level and on
the finding's own state. `Finding.ShouldInvestigate` in
`internal/ai/findings.go` is the gate, and it refuses in every one of these
cases.

- Autonomy is unset or `monitor`. Investigation only runs at `approval`,
  `assisted`, or `full`.
- The finding is resolved, dismissed, suppressed, or snoozed.
- The severity is not warning or critical. Info and watch findings are not
  investigated.
- A fix is already queued for approval, so the next move belongs to you.
- The finding reached a terminal outcome, such as fix verified, resolved, fix
  rejected, cannot fix, or needs attention.
- An investigation is already running, or the finding has already been
  investigated three times (`maxInvestigationAttempts`).
- The last investigation is still inside its cooldown (`investigationCooldown`
  is one hour by default, `investigationFixRetryCooldown` is twenty minutes
  after a failed fix or failed verification, and `investigationTimeoutCooldown`
  is ten minutes when a run that did not fail ends as timed out). Failed runs
  that produced no conclusion (empty outcome, timed out, or interrupted) and
  `fix_verification_unknown`
  carry no additional cooldown so the scheduled Patrol cadence owns the next
  assessment while keeping the three-attempt cap.

Patrol also recovers investigations that were left running and retries ones
that timed out. See `recoverStuckInvestigations` and
`retryTimedOutInvestigations` in `internal/ai/patrol_findings.go`. When an
investigation hands work back as `needs_attention` or `cannot_fix`,
`investigationMeasurementHandoff` in
`internal/config/patrol_investigation_telemetry.go` keeps the specific recorded
`HandoffReason` first and falls back to expired-action, `CommandsDisabled`, or
`GuestActionsUnavailable` capability metadata only when no specific reason was
recorded.

**Concurrency and deferred queue:** `GetPatrolInvestigationConcurrency()` in
`internal/config/ai.go` admits up to `3` parallel investigations on API
providers (`MaxConcurrentInvestigations`) and `1` at a time on Ollama and on
local `codex-subscription` and `claude-subscription` CLIs. An OpenAI-compatible
endpoint keeps `3`, wherever it runs, because Pulse cannot tell whether it
serves requests in parallel. When every slot is busy,
`FindingsStore.DeferInvestigation` in `internal/ai/patrol_investigation_queue.go`
holds up to `64` additional findings in memory (`maxDeferredInvestigations`),
dequeuing critical findings before warnings and then longest waiting
(`TakeNextDeferredInvestigation`), and re-checking `Finding.ShouldInvestigate`
before starting each queued run. Because the deferred list lives in memory,
waiting findings are picked up again on a later Patrol run after a restart.

### Turn budgets and stuck-run recovery

Investigation turns use caller-owned stall and deadline budgets in
`internal/ai/chat/agentic_investigation_budget.go` and `internal/ai/chat/agentic_final.go`:

- **Stream-idle timeout:** Streaming investigations enforce
  `PatrolProviderStreamIdleTimeout` (`60` seconds) between provider chunks.
  Buffered local Codex and Claude subscription CLIs widen that turn budget to
  `4` minutes (`patrolSubscriptionInvestigationTurnTimeout`). Both budgets
  carry over to the final narrative summary call (`ensureFinalTextResponse`) so
  slow or local providers do not drop to a short chunk default.
- **Summary deadline, conclusion reserve, and output-limit recovery:** Unlike
  interactive chat's 20-second summary cap, an investigation summary may use
  the remaining run deadline (`investigationSummaryTimeout`). Before starting
  another evidence turn, `investigationConclusionReserve` reserves
  `3 * max(slowestTurn, 20s) + 15s` (capped at half the run budget) so the
  conclusion and final summary can finish before the deadline. If a final
  response exhausts the model's output budget, Patrol runs one tool-free
  low-reasoning synthesis pass capped at `4,096` tokens
  (`investigationOutputLimitRecoveryAllowance`).
- **Stuck-run sweep:** `recoverStuckInvestigations` (`stuckInvestigationResult`
  and `abandonedInvestigationSession` in `internal/ai/patrol_findings.go`)
  gives a live run its original deadline plus a `5`-minute grace window
  (`investigationRunGrace`). Runs lost to a restart or shutdown close as
  `interrupted` while still spending an attempt toward the three-attempt cap so
  a crash loop cannot retry forever. Overdue live runs close as `timed_out`
  with `"Patrol stopped waiting for this investigation after it ran past its time limit."`
  so finding and session telemetry agree.

## Access and prompt-context boundaries

Patrol enforces separate access boundaries for host-command outputs, prompt
inputs, suppression rules, and autonomy controls in
`internal/api/router_routes_ai_relay.go` and `internal/api/action_authority.go`:

- **Host-command tool output withholding:** `GET /api/ai/patrol/stream`,
  `GET /api/ai/patrol/runs`, `GET /api/ai/patrol/runs/{id}`, and
  `GET /api/ai/findings/{id}/investigation/messages` require `ai:execute` and
  withhold Patrol's host-command tool outputs unless the caller also holds
  `execute` action authority.
- **Prompt-context inputs:** Saving, updating, or deleting Patrol objectives
  (`/api/ai/patrol/objectives`), modifying guest knowledge notes
  (`/api/ai/knowledge/save`, `/delete`, `/import`, `/clear`), setting finding
  notes (`/api/ai/patrol/findings/note`), and supplying non-empty free-text
  notes on `/api/ai/patrol/dismiss` or `/api/ai/patrol/resolve` enter Patrol's
  prompt context. Browser and proxy sessions require `execute` action authority
  (and API tokens require `ai:execute`), or Pulse refuses the write with HTTP
  `403` (`action_capability_denied`).
- **Standing suppressions and finding resets:** `POST /api/ai/patrol/suppress`,
  `POST /api/ai/patrol/suppressions`, `DELETE /api/ai/patrol/suppressions/{id}`
  for standing (non-`finding_`) rules, and `DELETE /api/ai/patrol/findings`
  require an organisation administrator with `ai:execute`. Reopening a dismissed
  finding (`finding_` prefix) remains available to signed-in callers with
  `ai:execute`.
- **Manual runs, reinvestigations, and autonomy settings:** Forcing a Patrol
  run (`POST /api/ai/patrol/run`) requires an instance administrator with
  `ai:execute`, and `POST /api/ai/findings/{id}/reinvestigate` requires both
  `plan` and `execute` action capabilities with `ai:execute` (plus Pulse Pro).
  `GET` and `PUT /api/ai/patrol/autonomy` and the Autopilot acknowledgement
  endpoints (`/api/ai/patrol/autonomy/acknowledgements*`) require an instance
  administrator with `settings:write`, with acknowledgements restricted to
  authenticated human sessions (API tokens are refused).

## Why it is built this way

Model judgement is good at explaining and correlating across mixed
infrastructure, while deterministic checks are reliable for triage context,
stale-finding cleanup, and post-fix verification. Keeping diagnosis inside the
original conversation avoids hidden second-pass guesses when a model omits an
assessment, while deterministic verifiers keep resolution claims grounded in
actual runtime state.

## Related reading

- [AI features](AI.md) for the overview and configuration.
- [Patrol autonomy](AI_AUTONOMY.md) for what each autonomy level permits.
- [Patrol qualification](AI_PATROL_QUALIFICATION.md) for the evidence and
  release-claim rules.
